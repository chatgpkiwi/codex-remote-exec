// Package agents contains the Codex integration contract and its test fake.
package agents

import (
	"context"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

// Capabilities describes options the Codex adapter can actually honor.
type Capabilities struct {
	PersistentThreads bool
	ReasoningEffort   bool
	StructuredOutput  bool
	Streaming         bool
}

type StartRequest struct {
	ProjectID       string
	ChatID          string
	WorkingDir      string
	Prompt          string
	ReasoningEffort domain.ReasoningEffort
}

type ContinueRequest struct {
	ProjectID       string
	ChatID          string
	WorkingDir      string
	Prompt          string
	ReasoningEffort domain.ReasoningEffort
	BackendThreadID string
}

type ResetRequest struct {
	ProjectID       string
	ChatID          string
	WorkingDir      string
	BackendThreadID string
}

type Response struct {
	Text            string
	BackendThreadID string
	Metadata        map[string]string
}

// CodingAgent isolates the Codex adapter from orchestration and supports the
// deterministic fake used by tests. It is not a public multi-agent extension
// point.
type CodingAgent interface {
	Name() string
	Start(context.Context, StartRequest) (Response, error)
	Continue(context.Context, ContinueRequest) (Response, error)
	Reset(context.Context, ResetRequest) error
	Capabilities(context.Context) Capabilities
}
