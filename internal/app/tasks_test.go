package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage/sqlite"
)

type phase4Services struct {
	db       *sqlite.DB
	root     string
	projects *ProjectService
	chats    *ChatService
	tasks    *TaskService
	fake     *agents.Fake
}

func newPhase4Services(t *testing.T, caps agents.Capabilities, delay time.Duration) *phase4Services {
	t.Helper()
	root := t.TempDir()
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := agents.NewFake("fake", caps)
	fake.Delay = delay
	reg, err := agents.NewRegistry("fake", fake)
	if err != nil {
		t.Fatal(err)
	}
	as, err := NewAgentService(reg, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningMedium)
	if err != nil {
		t.Fatal(err)
	}
	ps := NewProjectService(db.Projects(), db.Settings(), &fakeGit{}, WorkspacePolicy{Root: filepath.Join(root, "projects")})
	if err := osMkdir(filepath.Join(root, "projects")); err != nil {
		t.Fatal(err)
	}
	p, err := ps.Create(context.Background(), CreateProjectRequest{Name: "One"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ps.Select(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	cs, err := NewChatService(ps, db.Chats(), db.Settings(), as)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := NewTaskService(ps, cs, as, db.Invocations(), 100*time.Millisecond, 256, 128)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &phase4Services{db: db, root: root, projects: ps, chats: cs, tasks: ts, fake: fake}
}

// Keeping directory creation behind a tiny helper makes the fixture's intent
// clearer than exposing the workspace policy internals to task tests.
func osMkdir(path string) error { return os.Mkdir(path, 0700) }

func TestTaskStartsContinuesAndPersistsThread(t *testing.T) {
	s := newPhase4Services(t, agents.Capabilities{PersistentThreads: true, ReasoningEffort: true}, 0)
	c, err := s.chats.Create(context.Background(), CreateChatRequest{Title: "work"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "one"})
	if err != nil || first.Chat.BackendThreadID == nil {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "two"})
	if err != nil || second.Invocation.Status != domain.InvocationSucceeded {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	calls := s.fake.Calls()
	if len(calls) != 2 || calls[0].Operation != "start" || calls[1].Operation != "continue" {
		t.Fatalf("calls=%+v", calls)
	}
	stored, err := s.db.Chats().Get(context.Background(), c.ID)
	if err != nil || stored.BackendThreadID == nil || *stored.BackendThreadID != *first.Chat.BackendThreadID {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestActiveChatSurvivesRestart(t *testing.T) {
	s := newPhase4Services(t, agents.Capabilities{PersistentThreads: true, ReasoningEffort: true}, 0)
	created, err := s.chats.Create(context.Background(), CreateChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "persist"}); err != nil {
		t.Fatal(err)
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), filepath.Join(s.root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := NewProjectService(db.Projects(), db.Settings(), &fakeGit{}, WorkspacePolicy{Root: filepath.Join(s.root, "projects")})
	fake := agents.NewFake("fake", agents.Capabilities{PersistentThreads: true, ReasoningEffort: true})
	reg, err := agents.NewRegistry("fake", fake)
	if err != nil {
		t.Fatal(err)
	}
	as, err := NewAgentService(reg, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningMedium)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := NewChatService(ps, db.Chats(), db.Settings(), as)
	if err != nil {
		t.Fatal(err)
	}
	active, err := cs.Active(context.Background())
	if err != nil || active.ID != created.ID || active.BackendThreadID == nil {
		t.Fatalf("active=%+v err=%v", active, err)
	}
}

func TestChatResetPreservesAuditAndResumeIsExplicit(t *testing.T) {
	s := newPhase4Services(t, agents.Capabilities{PersistentThreads: true, ReasoningEffort: true}, 0)
	old, err := s.chats.Create(context.Background(), CreateChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "work"}); err != nil {
		t.Fatal(err)
	}
	abandoned, fresh, err := s.chats.Reset(context.Background(), old.ID)
	if err != nil || abandoned.Status != domain.ChatAbandoned || abandoned.ResetAt == nil || fresh.ID == old.ID || fresh.BackendThreadID != nil {
		t.Fatalf("old=%+v fresh=%+v err=%v", abandoned, fresh, err)
	}
	if _, err = s.chats.Select(context.Background(), old.ID); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("select err=%v", err)
	}
	if _, err = s.chats.Resume(context.Background(), old.ID); err != nil {
		t.Fatal(err)
	}
	if calls := s.fake.Calls(); len(calls) != 2 || calls[1].Operation != "reset" {
		t.Fatalf("calls=%+v", calls)
	}
}

func TestTaskCapabilityFailureAndCancellationAreAudited(t *testing.T) {
	s := newPhase4Services(t, agents.Capabilities{}, 0)
	if _, err := s.chats.Create(context.Background(), CreateChatRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "x"}); !errors.Is(err, domain.ErrUnsupportedCapability) {
		t.Fatalf("capability err=%v", err)
	}
	s.fake.Caps = agents.Capabilities{ReasoningEffort: true}
	s.fake.Delay = time.Second
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(10 * time.Millisecond); cancel() }()
	if _, err := s.tasks.Run(ctx, RunTaskRequest{Prompt: "cancel"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err=%v", err)
	}
	var status, message string
	if err := s.db.QueryRow(`SELECT status, error_text FROM invocations ORDER BY started_at DESC LIMIT 1`).Scan(&status, &message); err != nil || status != string(domain.InvocationFailed) || message == "" {
		t.Fatalf("audit status=%q message=%q err=%v", status, message, err)
	}
}

func TestPerChatSerializationAndIndependentChatConcurrency(t *testing.T) {
	s := newPhase4Services(t, agents.Capabilities{PersistentThreads: true, ReasoningEffort: true}, 70*time.Millisecond)
	one, err := s.chats.Create(context.Background(), CreateChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.chats.Create(context.Background(), CreateChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "same", ChatID: one.ID}); e != nil {
				t.Errorf("same chat: %v", e)
			}
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed < 130*time.Millisecond {
		t.Fatalf("same chat ran concurrently: %s", elapsed)
	}
	start = time.Now()
	wg = sync.WaitGroup{}
	for _, id := range []string{one.ID, two.ID} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, e := s.tasks.Run(context.Background(), RunTaskRequest{Prompt: "different", ChatID: id}); e != nil {
				t.Errorf("different chat: %v", e)
			}
		}(id)
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed >= 130*time.Millisecond {
		t.Fatalf("different chats serialized: %s", elapsed)
	}
}
