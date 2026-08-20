package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage/sqlite"
)

func selectionService(t *testing.T) (*AgentService, *sqlite.DB) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := agents.NewFake("fake", agents.Capabilities{ReasoningEffort: true})
	reg, err := agents.NewRegistry("fake", fake, agents.NewFake("second", agents.Capabilities{ReasoningEffort: true}))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewAgentService(reg, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningMedium)
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func TestSelectionPrecedence(t *testing.T) {
	s, db := selectionService(t)
	defer db.Close()
	projectAgent, projectEffort := "second", "high"
	chat := domain.Chat{AgentName: "fake", ReasoningEffort: domain.ReasoningLow}
	project := domain.Project{DefaultAgent: &projectAgent, DefaultReasoningEffort: &projectEffort}
	taskAgent, taskEffort := "second", domain.ReasoningMedium
	a, e, err := s.Resolve(context.Background(), project, chat, domain.Selection{AgentName: &taskAgent, ReasoningEffort: &taskEffort})
	if err != nil || a != "second" || e != domain.ReasoningMedium {
		t.Fatalf("%s/%s: %v", a, e, err)
	}
	a, e, err = s.Resolve(context.Background(), project, chat, domain.Selection{})
	if err != nil || a != "fake" || e != domain.ReasoningLow {
		t.Fatalf("chat=%s/%s: %v", a, e, err)
	}
	a, e, err = s.Resolve(context.Background(), project, domain.Chat{}, domain.Selection{})
	if err != nil || a != "second" || e != domain.ReasoningHigh {
		t.Fatalf("project=%s/%s: %v", a, e, err)
	}
}

func TestMutableSelectionPersistsAfterRestart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.db")
	db, err := sqlite.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	fake := agents.NewFake("fake", agents.Capabilities{ReasoningEffort: true})
	reg, err := agents.NewRegistry("fake", fake)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewAgentService(reg, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningMedium)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetGlobalReasoning(context.Background(), domain.ReasoningHigh); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err = NewAgentService(reg, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningLow)
	if err != nil {
		t.Fatal(err)
	}
	_, effort, err := s.GetGlobal(context.Background())
	if err != nil || effort != domain.ReasoningHigh {
		t.Fatalf("effort=%s err=%v", effort, err)
	}

	now := time.Now().UTC()
	p := domain.Project{ID: "p1", Name: "P", Slug: "p", RepoPath: "/tmp/p", CreatedAt: now, UpdatedAt: now}
	if err = db.Projects().Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	updated, err := s.SetProjectAgent(context.Background(), p.ID, "fake")
	if err != nil || updated.DefaultAgent == nil {
		t.Fatalf("project=%+v err=%v", updated, err)
	}
}
