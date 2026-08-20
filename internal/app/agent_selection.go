package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage"
)

const (
	settingAgentOverride     = "global_agent_override"
	settingReasoningOverride = "global_reasoning_effort_override"
)

type AgentService struct {
	registry        *agents.Registry
	projects        storage.ProjectRepository
	chats           storage.ChatRepository
	settings        storage.SettingsRepository
	globalReasoning domain.ReasoningEffort
}

func NewAgentService(registry *agents.Registry, projects storage.ProjectRepository, chats storage.ChatRepository, settings storage.SettingsRepository, globalReasoning domain.ReasoningEffort) (*AgentService, error) {
	if registry == nil {
		return nil, fmt.Errorf("%w: agent registry is required", domain.ErrValidation)
	}
	if err := globalReasoning.Validate(); err != nil {
		return nil, err
	}
	return &AgentService{registry: registry, projects: projects, chats: chats, settings: settings, globalReasoning: globalReasoning}, nil
}

func (s *AgentService) ListAgents() []agents.CodingAgent { return s.registry.List() }

// Agent returns a configured, enabled adapter by name.
func (s *AgentService) Agent(name string) (agents.CodingAgent, error) {
	if err := s.validateAgent(name); err != nil {
		return nil, err
	}
	return s.registry.Get(name)
}

func (s *AgentService) GetGlobal(ctx context.Context) (string, domain.ReasoningEffort, error) {
	agent := s.registry.Default()
	if value, err := s.settings.Get(ctx, settingAgentOverride); err == nil {
		agent = value
	} else if !isNotFound(err) {
		return "", "", err
	}
	effort := s.globalReasoning
	if value, err := s.settings.Get(ctx, settingReasoningOverride); err == nil {
		effort = domain.ReasoningEffort(value)
	} else if !isNotFound(err) {
		return "", "", err
	}
	if err := s.validateAgent(agent); err != nil {
		return "", "", err
	}
	if err := effort.Validate(); err != nil {
		return "", "", err
	}
	return agent, effort, nil
}

func (s *AgentService) SetGlobalAgent(ctx context.Context, name string) error {
	if err := s.validateAgent(name); err != nil {
		return err
	}
	return s.settings.Set(ctx, settingAgentOverride, name)
}
func (s *AgentService) SetGlobalReasoning(ctx context.Context, effort domain.ReasoningEffort) error {
	if err := effort.Validate(); err != nil {
		return err
	}
	return s.settings.Set(ctx, settingReasoningOverride, string(effort))
}

func (s *AgentService) SetProjectAgent(ctx context.Context, projectID, name string) (domain.Project, error) {
	if err := s.validateAgent(name); err != nil {
		return domain.Project{}, err
	}
	p, err := s.projects.Get(ctx, projectID)
	if err != nil {
		return p, err
	}
	p.DefaultAgent = &name
	p.UpdatedAt = time.Now().UTC()
	if err = s.projects.Update(ctx, p); err != nil {
		return domain.Project{}, err
	}
	return p, nil
}
func (s *AgentService) SetProjectReasoning(ctx context.Context, projectID string, effort domain.ReasoningEffort) (domain.Project, error) {
	if err := effort.Validate(); err != nil {
		return domain.Project{}, err
	}
	p, err := s.projects.Get(ctx, projectID)
	if err != nil {
		return p, err
	}
	value := string(effort)
	p.DefaultReasoningEffort = &value
	p.UpdatedAt = time.Now().UTC()
	if err = s.projects.Update(ctx, p); err != nil {
		return domain.Project{}, err
	}
	return p, nil
}
func (s *AgentService) SetChatAgent(ctx context.Context, chatID, name string) (domain.Chat, error) {
	if err := s.validateAgent(name); err != nil {
		return domain.Chat{}, err
	}
	c, err := s.chats.Get(ctx, chatID)
	if err != nil {
		return c, err
	}
	c.AgentName = name
	c.UpdatedAt = time.Now().UTC()
	if err = s.chats.Update(ctx, c); err != nil {
		return domain.Chat{}, err
	}
	return c, nil
}
func (s *AgentService) SetChatReasoning(ctx context.Context, chatID string, effort domain.ReasoningEffort) (domain.Chat, error) {
	if err := effort.Validate(); err != nil {
		return domain.Chat{}, err
	}
	c, err := s.chats.Get(ctx, chatID)
	if err != nil {
		return c, err
	}
	c.ReasoningEffort = effort
	c.UpdatedAt = time.Now().UTC()
	if err = s.chats.Update(ctx, c); err != nil {
		return domain.Chat{}, err
	}
	return c, nil
}

// Resolve applies task, chat, project, then global precedence. Empty chat
// fields mean "no override" for callers that construct an in-memory chat.
func (s *AgentService) Resolve(ctx context.Context, project domain.Project, chat domain.Chat, task domain.Selection) (string, domain.ReasoningEffort, error) {
	globalAgent, globalEffort, err := s.GetGlobal(ctx)
	if err != nil {
		return "", "", err
	}
	agent := globalAgent
	if project.DefaultAgent != nil && strings.TrimSpace(*project.DefaultAgent) != "" {
		agent = *project.DefaultAgent
	}
	if chat.AgentName != "" {
		agent = chat.AgentName
	}
	if task.AgentName != nil {
		agent = *task.AgentName
	}
	effort := globalEffort
	if project.DefaultReasoningEffort != nil && *project.DefaultReasoningEffort != "" {
		effort = domain.ReasoningEffort(*project.DefaultReasoningEffort)
	}
	if chat.ReasoningEffort != "" {
		effort = chat.ReasoningEffort
	}
	if task.ReasoningEffort != nil {
		effort = *task.ReasoningEffort
	}
	if err := s.validateAgent(agent); err != nil {
		return "", "", err
	}
	if err := effort.Validate(); err != nil {
		return "", "", err
	}
	return agent, effort, nil
}

func (s *AgentService) validateAgent(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: agent name is required", domain.ErrValidation)
	}
	if _, err := s.registry.Get(name); err != nil {
		return fmt.Errorf("%w: %s", domain.ErrUnknownAgent, name)
	}
	return nil
}
func isNotFound(err error) bool {
	return errors.Is(err, domain.ErrNotFound)
}
