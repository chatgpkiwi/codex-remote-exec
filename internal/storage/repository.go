package storage

import (
	"context"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

type ProjectRepository interface {
	Create(context.Context, domain.Project) error
	Get(context.Context, string) (domain.Project, error)
	GetBySlug(context.Context, string) (domain.Project, error)
	List(context.Context) ([]domain.Project, error)
	Update(context.Context, domain.Project) error
}
type ChatRepository interface {
	Create(context.Context, domain.Chat) error
	Get(context.Context, string) (domain.Chat, error)
	ListByProject(context.Context, string) ([]domain.Chat, error)
	Update(context.Context, domain.Chat) error
}
type InvocationRepository interface {
	Create(context.Context, domain.Invocation) error
	Finish(context.Context, string, time.Time, *string) error
	Fail(context.Context, string, time.Time, string) error
	CompleteWithChat(context.Context, string, time.Time, string, domain.Chat) error
	Get(context.Context, string) (domain.Invocation, error)
}
type SettingsRepository interface {
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string) error
}
