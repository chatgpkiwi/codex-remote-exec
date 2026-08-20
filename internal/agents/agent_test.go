package agents

import (
	"context"
	"errors"
	"testing"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

func TestFakeLifecycleAndCalls(t *testing.T) {
	f := NewFake("fake", Capabilities{PersistentThreads: true, ReasoningEffort: true})
	r, err := f.Start(context.Background(), StartRequest{Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if r.BackendThreadID != "fake-thread-1" {
		t.Fatalf("thread=%q", r.BackendThreadID)
	}
	if _, err = f.Continue(context.Background(), ContinueRequest{Prompt: "two", BackendThreadID: r.BackendThreadID}); err != nil {
		t.Fatal(err)
	}
	if err = f.Reset(context.Background(), ResetRequest{BackendThreadID: r.BackendThreadID}); err != nil {
		t.Fatal(err)
	}
	if got := f.Calls(); len(got) != 3 || got[1].ThreadID != r.BackendThreadID {
		t.Fatalf("calls=%+v", got)
	}
}
func TestRegistryRejectsUnavailableDefaultAndSupportsCapabilities(t *testing.T) {
	fake := NewFake("fake", Capabilities{})
	if _, err := NewRegistry("missing", fake); err == nil {
		t.Fatal("expected unavailable default")
	}
	r, err := NewRegistry("fake", fake)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := r.Get("fake")
	if err = RequireReasoning(a, "high"); !errors.Is(err, domain.ErrUnsupportedCapability) {
		t.Fatalf("err=%v", err)
	}
	if _, err = r.Get("missing"); !errors.Is(err, domain.ErrUnknownAgent) {
		t.Fatalf("missing lookup err=%v", err)
	}
}

func TestRegistryRejectsDuplicateAgent(t *testing.T) {
	if _, err := NewRegistry("fake", NewFake("fake", Capabilities{}), NewFake("fake", Capabilities{})); err == nil {
		t.Fatal("expected duplicate agent error")
	}
}

func TestFakeInjectedFailureAndCancellation(t *testing.T) {
	f := NewFake("fake", Capabilities{PersistentThreads: true})
	f.StartError = errors.New("injected")
	if _, err := f.Start(context.Background(), StartRequest{}); !errors.Is(err, f.StartError) {
		t.Fatalf("start err=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.StartError = nil
	if _, err := f.Start(ctx, StartRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err=%v", err)
	}
}
