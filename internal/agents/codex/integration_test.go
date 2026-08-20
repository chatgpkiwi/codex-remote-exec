package codex

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

// This test deliberately requires an explicit opt-in because it reaches a
// real authenticated Codex backend and can consume account capacity.
func TestIntegrationRealCodex(t *testing.T) {
	if os.Getenv("CODEX_RUN_INTEGRATION") != "1" {
		t.Skip("set CODEX_RUN_INTEGRATION=1 with a configured authenticated Codex CLI")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex executable is unavailable")
	}
	a, err := NewWithOptions(Options{Name: "codex", Command: "codex", TurnTimeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r, err := a.Start(context.Background(), agents.StartRequest{ProjectID: "integration", ChatID: "integration", WorkingDir: dir, Prompt: "Reply with exactly: integration ok", ReasoningEffort: domain.ReasoningLow})
	if err != nil {
		t.Fatal(err)
	}
	if r.BackendThreadID == "" || r.Text == "" {
		t.Fatalf("incomplete response: %+v", r)
	}
}
