package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage"
)

const (
	defaultInvocationTimeout = 2 * time.Minute
	defaultInputLimit        = 64 * 1024
	defaultOutputLimit       = 64 * 1024
)

type TaskService struct {
	projects  *ProjectService
	chats     *ChatService
	agents    *AgentService
	invokes   storage.InvocationRepository
	timeout   time.Duration
	inputMax  int
	outputMax int
	locks     chatLocks
}

func NewTaskService(projects *ProjectService, chats *ChatService, agentService *AgentService, invocations storage.InvocationRepository, timeout time.Duration, inputLimit, outputLimit int) (*TaskService, error) {
	if projects == nil || chats == nil || agentService == nil || invocations == nil {
		return nil, fmt.Errorf("%w: task service dependencies are required", domain.ErrValidation)
	}
	if timeout <= 0 {
		timeout = defaultInvocationTimeout
	}
	if inputLimit <= 0 {
		inputLimit = defaultInputLimit
	}
	if outputLimit <= 0 {
		outputLimit = defaultOutputLimit
	}
	return &TaskService{projects: projects, chats: chats, agents: agentService, invokes: invocations, timeout: timeout, inputMax: inputLimit, outputMax: outputLimit, locks: chatLocks{entries: make(map[string]*chatLock)}}, nil
}

type RunTaskRequest struct {
	Prompt    string
	ChatID    string // Empty means the active chat of the active project.
	Selection domain.Selection
}
type TaskResult struct {
	Project         domain.Project
	Chat            domain.Chat
	Invocation      domain.Invocation
	Agent           string
	ReasoningEffort domain.ReasoningEffort
	Response        string
	BackendMetadata map[string]string
}

func (s *TaskService) Run(ctx context.Context, req RunTaskRequest) (TaskResult, error) {
	if strings.TrimSpace(req.Prompt) == "" || len(req.Prompt) > s.inputMax {
		return TaskResult{}, fmt.Errorf("%w: prompt must be between 1 and %d bytes", domain.ErrValidation, s.inputMax)
	}
	p, err := s.projects.Active(ctx)
	if err != nil {
		return TaskResult{}, err
	}
	c, err := s.taskChat(ctx, req.ChatID)
	if err != nil {
		return TaskResult{}, err
	}
	release := s.locks.lock(c.ID)
	defer release()
	// Reload after acquiring the lock so reset/resume or a prior turn cannot
	// leave this task using stale backend identity.
	c, err = s.taskChat(ctx, req.ChatID)
	if err != nil {
		return TaskResult{}, err
	}
	agentName, effort, err := s.agents.Resolve(ctx, p, c, req.Selection)
	if err != nil {
		return TaskResult{}, err
	}
	a, err := s.agents.Agent(agentName)
	if err != nil {
		return TaskResult{}, err
	}
	if err = agents.RequireReasoning(a, effort); err != nil {
		return TaskResult{}, err
	}
	now := time.Now().UTC()
	i := domain.Invocation{ID: newID("i"), ProjectID: p.ID, ChatID: c.ID, AgentName: agentName, ReasoningEffort: effort, RequestText: req.Prompt, Status: domain.InvocationRunning, StartedAt: now}
	if err = s.invokes.Create(ctx, i); err != nil {
		return TaskResult{}, fmt.Errorf("%w: create invocation: %v", domain.ErrPersistence, err)
	}
	turnCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var response agents.Response
	if c.BackendThreadID != nil && a.Capabilities(turnCtx).PersistentThreads {
		response, err = a.Continue(turnCtx, agents.ContinueRequest{ProjectID: p.ID, ChatID: c.ID, WorkingDir: p.RepoPath, Prompt: req.Prompt, ReasoningEffort: effort, BackendThreadID: *c.BackendThreadID})
	} else {
		response, err = a.Start(turnCtx, agents.StartRequest{ProjectID: p.ID, ChatID: c.ID, WorkingDir: p.RepoPath, Prompt: req.Prompt, ReasoningEffort: effort})
	}
	if err != nil {
		mapped := mapTaskError(err, turnCtx)
		s.finishFailure(i.ID, mapped)
		return TaskResult{}, mapped
	}
	text := bound(response.Text, s.outputMax)
	if response.BackendThreadID != "" {
		c.BackendThreadID = &response.BackendThreadID
	}
	c.UpdatedAt = time.Now().UTC()
	finished := time.Now().UTC()
	if err = s.invokes.CompleteWithChat(context.Background(), i.ID, finished, text, c); err != nil {
		persistErr := fmt.Errorf("%w: backend succeeded but its result could not be persisted: %v", domain.ErrPersistence, err)
		s.finishFailure(i.ID, persistErr)
		return TaskResult{}, persistErr
	}
	i.Status, i.FinishedAt, i.ResponseSummary = domain.InvocationSucceeded, &finished, &text
	return TaskResult{Project: p, Chat: c, Invocation: i, Agent: agentName, ReasoningEffort: effort, Response: text, BackendMetadata: sanitizeMetadata(response.Metadata)}, nil
}

func (s *TaskService) taskChat(ctx context.Context, id string) (domain.Chat, error) {
	if id == "" {
		return s.chats.Active(ctx)
	}
	c, err := s.chats.Get(ctx, id)
	if err != nil {
		return domain.Chat{}, err
	}
	if c.Status != domain.ChatActive {
		return domain.Chat{}, fmt.Errorf("%w: chat is abandoned", domain.ErrInvalidState)
	}
	return c, nil
}

func (s *TaskService) finishFailure(id string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.invokes.Fail(ctx, id, time.Now().UTC(), sanitizeError(err.Error()))
}
func mapTaskError(err error, ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: invocation exceeded its timeout", domain.ErrTimeout)
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	return fmt.Errorf("%w: %s", domain.ErrBackend, sanitizeError(err.Error()))
}
func bound(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	if limit <= len("…") {
		return value[:limit]
	}
	return value[:limit-len("…")] + "…"
}

var credentialURL = regexp.MustCompile(`://[^/@\s]+:[^/@\s]+@`)

func sanitizeError(value string) string {
	value = credentialURL.ReplaceAllString(value, "://<redacted>@")
	return bound(strings.TrimSpace(value), 1024)
}
func sanitizeMetadata(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[bound(k, 128)] = bound(v, 1024)
	}
	return out
}

type chatLock struct {
	mu   sync.Mutex
	refs int
}
type chatLocks struct {
	mu      sync.Mutex
	entries map[string]*chatLock
}

func (l *chatLocks) lock(id string) func() {
	l.mu.Lock()
	entry := l.entries[id]
	if entry == nil {
		entry = &chatLock{}
		l.entries[id] = entry
	}
	entry.refs++
	l.mu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, id)
		}
		l.mu.Unlock()
	}
}
