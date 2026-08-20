package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrNotFound              = errors.New("not found")
	ErrValidation            = errors.New("validation error")
	ErrPersistence           = errors.New("persistence error")
	ErrInvalidState          = errors.New("invalid state")
	ErrNoActiveProject       = errors.New("no active project")
	ErrNoActiveChat          = errors.New("no active chat")
	ErrSecurity              = errors.New("security violation")
	ErrGit                   = errors.New("git failure")
	ErrTimeout               = errors.New("operation timed out")
	ErrUnknownAgent          = errors.New("unknown agent")
	ErrUnsupportedCapability = errors.New("unsupported capability")
	ErrBackend               = errors.New("backend failure")
)

type ReasoningEffort string

const (
	ReasoningLow    ReasoningEffort = "low"
	ReasoningMedium ReasoningEffort = "medium"
	ReasoningHigh   ReasoningEffort = "high"
)

func (r ReasoningEffort) Validate() error {
	if r != ReasoningLow && r != ReasoningMedium && r != ReasoningHigh {
		return fmt.Errorf("%w: reasoning effort must be low, medium, or high", ErrValidation)
	}
	return nil
}

type Project struct {
	ID, Name, Slug, RepoPath                      string
	RepoURL, DefaultAgent, DefaultReasoningEffort *string
	CreatedAt, UpdatedAt                          time.Time
	ArchivedAt                                    *time.Time
}

func (p Project) Available() bool { return p.ArchivedAt == nil }

type ChatStatus string

const (
	ChatActive    ChatStatus = "active"
	ChatAbandoned ChatStatus = "abandoned"
)

type Chat struct {
	ID, ProjectID string
	Title         string
	// AgentName and ReasoningEffort are optional chat-level overrides. Empty
	// values inherit project/global settings through AgentService.Resolve.
	AgentName            string
	ReasoningEffort      ReasoningEffort
	BackendThreadID      *string
	Status               ChatStatus
	CreatedAt, UpdatedAt time.Time
	ResetAt              *time.Time
}

// Selection stores optional task-level choices without coupling domain objects
// to any concrete backend.
type Selection struct {
	AgentName       *string
	ReasoningEffort *ReasoningEffort
}

type InvocationStatus string

const (
	InvocationRunning   InvocationStatus = "running"
	InvocationSucceeded InvocationStatus = "succeeded"
	InvocationFailed    InvocationStatus = "failed"
)

type Invocation struct {
	ID, ProjectID, ChatID, AgentName, RequestText string
	ReasoningEffort                               ReasoningEffort
	ResponseSummary, ErrorText                    *string
	Status                                        InvocationStatus
	StartedAt                                     time.Time
	FinishedAt                                    *time.Time
}

func ValidateNonEmpty(value, field string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: %s is required", ErrValidation, field)
	}
	return nil
}
