package codex

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

func TestFixtureCodexExec(t *testing.T) {
	if os.Getenv("GO_WANT_CODEX_FIXTURE") != "1" {
		return
	}
	mode := os.Getenv("CODEX_FIXTURE_MODE")
	if mode == "timeout" {
		select {}
	}
	if mode == "exit" {
		fmt.Fprintln(os.Stderr, "Bearer secret-token")
		os.Exit(9)
	}
	if mode == "malformed" {
		fmt.Println("{")
		return
	}
	if mode == "oversized" {
		fmt.Printf(`{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}`+"\n", strings.Repeat("x", 4096))
		return
	}
	args := os.Args
	if mode == "validate" {
		wd, _ := os.Getwd()
		if wd != os.Getenv("CODEX_EXPECTED_CWD") || !slices.Contains(args, `model_reasoning_effort="high"`) {
			fmt.Fprintln(os.Stderr, "cwd/effort mapping failed")
			os.Exit(8)
		}
	}
	fmt.Println(`{"type":"thread.started","thread_id":"thread-1"}`)
	fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"fixture response"}}`)
}

func fixture(t *testing.T, mode string, configure ...func(*Options)) *Adapter {
	t.Helper()
	env := append(os.Environ(), "GO_WANT_CODEX_FIXTURE=1", "CODEX_FIXTURE_MODE="+mode)
	opts := Options{
		Name: "codex", Command: os.Args[0], ArgsPrefix: []string{"-test.run=TestFixtureCodexExec", "--"},
		Env: env, TurnTimeout: 5 * time.Second, MaxOutputBytes: 1024, MaxStderrBytes: 256,
	}
	for _, apply := range configure {
		apply(&opts)
	}
	adapter, err := NewWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func TestStartContinueAndReset(t *testing.T) {
	dir := t.TempDir()
	adapter := fixture(t, "")
	response, err := adapter.Start(context.Background(), agents.StartRequest{WorkingDir: dir, Prompt: "one", ReasoningEffort: domain.ReasoningHigh})
	if err != nil {
		t.Fatal(err)
	}
	if response.BackendThreadID != "thread-1" || response.Text != "fixture response" || response.Metadata["protocol"] != "codex-exec-jsonl" {
		t.Fatalf("response=%+v", response)
	}
	response, err = adapter.Continue(context.Background(), agents.ContinueRequest{WorkingDir: dir, Prompt: "two", BackendThreadID: response.BackendThreadID, ReasoningEffort: domain.ReasoningLow})
	if err != nil || response.BackendThreadID != "thread-1" {
		t.Fatalf("response=%+v err=%v", response, err)
	}
	if err := adapter.Reset(context.Background(), agents.ResetRequest{BackendThreadID: "thread-1"}); err != nil {
		t.Fatal(err)
	}
}

func TestStartMapsWorkingDirectoryAndReasoningEffort(t *testing.T) {
	dir := t.TempDir()
	adapter := fixture(t, "validate", func(options *Options) {
		options.Env = append(options.Env, "CODEX_EXPECTED_CWD="+dir)
	})
	if _, err := adapter.Start(context.Background(), agents.StartRequest{WorkingDir: dir, Prompt: "one", ReasoningEffort: domain.ReasoningHigh}); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolFailureModesAreBoundedAndRedacted(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name, mode string
		configure  func(*Options)
	}{
		{"malformed", "malformed", func(*Options) {}},
		{"oversized", "oversized", func(o *Options) { o.MaxOutputBytes = 128 }},
		{"timeout", "timeout", func(o *Options) { o.TurnTimeout = 20 * time.Millisecond }},
		{"process exit redacted", "exit", func(*Options) {}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter := fixture(t, test.mode, test.configure)
			_, err := adapter.Start(context.Background(), agents.StartRequest{WorkingDir: dir, Prompt: "one", ReasoningEffort: domain.ReasoningMedium})
			if err == nil {
				t.Fatal("expected failure")
			}
			if strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("secret leaked: %v", err)
			}
		})
	}
}

func TestCancellationAndValidation(t *testing.T) {
	adapter := fixture(t, "timeout")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := adapter.Start(ctx, agents.StartRequest{WorkingDir: t.TempDir(), Prompt: "one", ReasoningEffort: domain.ReasoningMedium}); err == nil {
		t.Fatal("expected cancellation")
	}
	if _, err := adapter.Continue(context.Background(), agents.ContinueRequest{ReasoningEffort: domain.ReasoningMedium}); err == nil {
		t.Fatal("expected missing session ID")
	}
}

func TestParseJSONL(t *testing.T) {
	id, text, err := parseJSONL("{\"type\":\"thread.started\",\"thread_id\":\"abc\"}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"done\"}}\n")
	if err != nil || id != "abc" || text != "done" {
		t.Fatalf("id=%q text=%q err=%v", id, text, err)
	}
}
