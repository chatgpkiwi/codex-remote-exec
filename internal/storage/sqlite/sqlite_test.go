package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "nested", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}
func project(id string) domain.Project {
	now := time.Now().UTC()
	return domain.Project{ID: id, Name: "Test", Slug: "test-" + id, RepoPath: "/tmp/" + id, CreatedAt: now, UpdatedAt: now}
}

func TestMigrationsIdempotentAndConstraints(t *testing.T) {
	d := openTest(t)
	var n int
	if err := d.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n); err != nil || n != 3 {
		t.Fatalf("migration count %d: %v", n, err)
	}
	p := project("p1")
	if err := d.Projects().Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if err := d.Projects().Create(context.Background(), p); err == nil {
		t.Fatal("expected unique constraint")
	}
}

func TestProjectChatInvocationLifecycleSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	ctx := context.Background()
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	p := project("p1")
	if err = d.Projects().Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	c := domain.Chat{ID: "c1", ProjectID: p.ID, AgentName: "fake", ReasoningEffort: domain.ReasoningMedium, Status: domain.ChatActive, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	if err = d.Chats().Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	thread := "thread-1"
	c.BackendThreadID = &thread
	c.UpdatedAt = time.Now().UTC()
	if err = d.Chats().Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	i := domain.Invocation{ID: "i1", ProjectID: p.ID, ChatID: c.ID, AgentName: "fake", ReasoningEffort: domain.ReasoningMedium, RequestText: "hello", Status: domain.InvocationRunning, StartedAt: time.Now().UTC()}
	if err = d.Invocations().Create(ctx, i); err != nil {
		t.Fatal(err)
	}
	summary := "done"
	if err = d.Invocations().Finish(ctx, i.ID, time.Now().UTC(), &summary); err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.Chats().Get(ctx, "c1")
	if err != nil || got.BackendThreadID == nil || *got.BackendThreadID != thread {
		t.Fatalf("chat persistence: %+v %v", got, err)
	}
	gotI, err := d.Invocations().Get(ctx, "i1")
	if err != nil || gotI.Status != domain.InvocationSucceeded || gotI.ResponseSummary == nil {
		t.Fatalf("invocation persistence: %+v %v", gotI, err)
	}
}

func TestMissingReturnsSentinel(t *testing.T) {
	d := openTest(t)
	_, err := d.Projects().Get(context.Background(), "missing")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error %v", err)
	}
}
