package app

import (
	"context"
	"fmt"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage"
)

type ChatService struct {
	projects *ProjectService
	chats    storage.ChatRepository
	settings storage.SettingsRepository
	agents   *AgentService
}

func NewChatService(projects *ProjectService, chats storage.ChatRepository, settings storage.SettingsRepository, agentService *AgentService) (*ChatService, error) {
	if projects == nil || chats == nil || settings == nil || agentService == nil {
		return nil, fmt.Errorf("%w: chat service dependencies are required", domain.ErrValidation)
	}
	return &ChatService{projects: projects, chats: chats, settings: settings, agents: agentService}, nil
}

type CreateChatRequest struct {
	Title     string
	Selection domain.Selection
}

func activeChatKey(projectID string) string { return "active_chat_id:" + projectID }

func (s *ChatService) Create(ctx context.Context, req CreateChatRequest) (domain.Chat, error) {
	p, err := s.projects.Active(ctx)
	if err != nil {
		return domain.Chat{}, err
	}
	if len(req.Title) > 256 {
		return domain.Chat{}, fmt.Errorf("%w: chat title exceeds 256 bytes", domain.ErrValidation)
	}
	// Resolve validates explicit overrides without snapshotting inherited values.
	if _, _, err = s.agents.Resolve(ctx, p, domain.Chat{}, req.Selection); err != nil {
		return domain.Chat{}, err
	}
	now := time.Now().UTC()
	c := domain.Chat{ID: newID("c"), ProjectID: p.ID, Title: req.Title, Status: domain.ChatActive, CreatedAt: now, UpdatedAt: now}
	if req.Selection.AgentName != nil {
		c.AgentName = *req.Selection.AgentName
	}
	if req.Selection.ReasoningEffort != nil {
		c.ReasoningEffort = *req.Selection.ReasoningEffort
	}
	if err = s.chats.Create(ctx, c); err != nil {
		return domain.Chat{}, fmt.Errorf("%w: create chat: %v", domain.ErrPersistence, err)
	}
	if err = s.settings.Set(ctx, activeChatKey(p.ID), c.ID); err != nil {
		return domain.Chat{}, fmt.Errorf("%w: save active chat: %v", domain.ErrPersistence, err)
	}
	return c, nil
}

func (s *ChatService) List(ctx context.Context) ([]domain.Chat, error) {
	p, err := s.projects.Active(ctx)
	if err != nil {
		return nil, err
	}
	return s.chats.ListByProject(ctx, p.ID)
}

func (s *ChatService) Get(ctx context.Context, id string) (domain.Chat, error) {
	p, err := s.projects.Active(ctx)
	if err != nil {
		return domain.Chat{}, err
	}
	c, err := s.chats.Get(ctx, id)
	if err != nil {
		return domain.Chat{}, err
	}
	if c.ProjectID != p.ID {
		return domain.Chat{}, fmt.Errorf("%w: chat belongs to another project", domain.ErrValidation)
	}
	return c, nil
}

func (s *ChatService) Select(ctx context.Context, id string) (domain.Chat, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return domain.Chat{}, err
	}
	if c.Status != domain.ChatActive {
		return domain.Chat{}, fmt.Errorf("%w: chat is abandoned; use resume", domain.ErrInvalidState)
	}
	if err := s.settings.Set(ctx, activeChatKey(c.ProjectID), c.ID); err != nil {
		return domain.Chat{}, fmt.Errorf("%w: save active chat: %v", domain.ErrPersistence, err)
	}
	return c, nil
}

func (s *ChatService) Active(ctx context.Context) (domain.Chat, error) {
	p, err := s.projects.Active(ctx)
	if err != nil {
		return domain.Chat{}, err
	}
	id, err := s.settings.Get(ctx, activeChatKey(p.ID))
	if err != nil || id == "" {
		return domain.Chat{}, domain.ErrNoActiveChat
	}
	c, err := s.chats.Get(ctx, id)
	if err != nil || c.ProjectID != p.ID || c.Status != domain.ChatActive {
		return domain.Chat{}, domain.ErrNoActiveChat
	}
	return c, nil
}

// Resume is the only operation that can reactivate an abandoned chat.
func (s *ChatService) Resume(ctx context.Context, id string) (domain.Chat, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return domain.Chat{}, err
	}
	if c.Status == domain.ChatAbandoned {
		c.Status = domain.ChatActive
		c.UpdatedAt = time.Now().UTC()
		if err = s.chats.Update(ctx, c); err != nil {
			return domain.Chat{}, fmt.Errorf("%w: resume chat: %v", domain.ErrPersistence, err)
		}
	}
	if err = s.settings.Set(ctx, activeChatKey(c.ProjectID), c.ID); err != nil {
		return domain.Chat{}, fmt.Errorf("%w: save active chat: %v", domain.ErrPersistence, err)
	}
	return c, nil
}

// Reset abandons the selected chat while preserving its audit history, then
// creates and selects a fresh inherited conversation.
func (s *ChatService) Reset(ctx context.Context, id string) (domain.Chat, domain.Chat, error) {
	old, err := s.Get(ctx, id)
	if err != nil {
		return domain.Chat{}, domain.Chat{}, err
	}
	if old.Status != domain.ChatActive {
		return domain.Chat{}, domain.Chat{}, fmt.Errorf("%w: chat is already abandoned", domain.ErrInvalidState)
	}
	if old.BackendThreadID != nil {
		p, e := s.projects.Active(ctx)
		if e != nil {
			return domain.Chat{}, domain.Chat{}, e
		}
		name, _, e := s.agents.Resolve(ctx, p, old, domain.Selection{})
		if e != nil {
			return domain.Chat{}, domain.Chat{}, e
		}
		a, e := s.agents.Agent(name)
		if e != nil {
			return domain.Chat{}, domain.Chat{}, e
		}
		if e = a.Reset(ctx, agents.ResetRequest{ProjectID: p.ID, ChatID: old.ID, WorkingDir: p.RepoPath, BackendThreadID: *old.BackendThreadID}); e != nil {
			return domain.Chat{}, domain.Chat{}, fmt.Errorf("%w: reset chat backend: %v", domain.ErrBackend, e)
		}
	}
	now := time.Now().UTC()
	old.Status, old.ResetAt, old.UpdatedAt = domain.ChatAbandoned, &now, now
	if err = s.chats.Update(ctx, old); err != nil {
		return domain.Chat{}, domain.Chat{}, fmt.Errorf("%w: abandon chat: %v", domain.ErrPersistence, err)
	}
	fresh, err := s.Create(ctx, CreateChatRequest{})
	if err != nil {
		return domain.Chat{}, domain.Chat{}, err
	}
	return old, fresh, nil
}
