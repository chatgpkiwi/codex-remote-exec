package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/git"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage/sqlite"
)

type fakeGit struct{ initialized, cloned []string }

func (f *fakeGit) Init(_ context.Context, path string) error {
	f.initialized = append(f.initialized, path)
	return nil
}
func (f *fakeGit) Clone(_ context.Context, _, path string) error {
	f.cloned = append(f.cloned, path)
	return nil
}
func (f *fakeGit) Status(_ context.Context, path string) (git.Status, error) {
	return git.Status{Clean: true}, nil
}
func (f *fakeGit) Diff(_ context.Context, _ string, view git.DiffView) (git.Diff, error) {
	return git.Diff{View: view}, nil
}
func (f *fakeGit) Commit(_ context.Context, _ string, _ string) (git.Commit, error) {
	return git.Commit{}, nil
}

func service(t *testing.T) (*ProjectService, *sqlite.DB, *fakeGit, string) {
	t.Helper()
	root := t.TempDir()
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeGit{}
	return NewProjectService(db.Projects(), db.Settings(), f, WorkspacePolicy{Root: filepath.Join(root, "projects")}), db, f, root
}
func TestCreateSelectActiveAndRestart(t *testing.T) {
	s, db, f, root := service(t)
	defer db.Close()
	if err := os.Mkdir(filepath.Join(root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(context.Background(), CreateProjectRequest{Name: "My Project"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Slug != "my-project" || len(f.initialized) != 1 {
		t.Fatalf("project=%+v git=%+v", p, f)
	}
	if _, err = s.Select(context.Background(), p.Slug); err != nil {
		t.Fatal(err)
	}
	active, err := s.Active(context.Background())
	if err != nil || active.ID != p.ID {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	if _, err = s.Create(context.Background(), CreateProjectRequest{Name: "My Project", Slug: p.Slug}); err == nil {
		t.Fatal("expected duplicate")
	}
}
func TestCloneAndPathPolicy(t *testing.T) {
	s, db, f, root := service(t)
	defer db.Close()
	if err := os.Mkdir(filepath.Join(root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(context.Background(), CreateProjectRequest{Name: "Clone", CloneURL: "file:///tmp/source"})
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoURL == nil || len(f.cloned) != 1 {
		t.Fatalf("clone=%+v git=%+v", p, f)
	}
	if _, err = s.policy.Path("../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	outside := t.TempDir()
	link := filepath.Join(root, "projects", "link")
	if err = os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err = s.policy.Path("link"); err == nil {
		t.Fatal("expected symlink rejection")
	}
}
func TestUnavailableActiveProjectIsExplicit(t *testing.T) {
	s, db, _, root := service(t)
	defer db.Close()
	if err := os.Mkdir(filepath.Join(root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	p := domain.Project{ID: "p1", Name: "P", Slug: "p", RepoPath: filepath.Join(root, "projects", "p"), CreatedAt: now, UpdatedAt: now}
	if err := db.Projects().Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	_ = db.Settings().Set(context.Background(), "active_project_id", p.ID)
	if _, err := s.Active(context.Background()); err != domain.ErrNoActiveProject {
		t.Fatalf("err=%v", err)
	}
}

func TestGitOperationsAreScopedToActiveProject(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewProjectService(db.Projects(), db.Settings(), git.CommandRunner{}, WorkspacePolicy{Root: filepath.Join(root, "projects")})
	one, err := s.Create(context.Background(), CreateProjectRequest{Name: "One"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Create(context.Background(), CreateProjectRequest{Name: "Two"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(one.RepoPath, "only-one.txt"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Select(context.Background(), one.ID); err != nil {
		t.Fatal(err)
	}
	diff, err := s.Diff(context.Background(), git.DiffWorkingTree)
	if err != nil || diff.Output != "" { // untracked files are intentionally absent from Git diff.
		t.Fatalf("untracked diff=%+v err=%v", diff, err)
	}
	firstStatus, err := s.Status(context.Background())
	if err != nil || firstStatus.Clean || len(firstStatus.Entries) != 1 || firstStatus.Entries[0].Path != "only-one.txt" {
		t.Fatalf("first project status=%+v err=%v", firstStatus, err)
	}
	if _, err := s.Select(context.Background(), two.ID); err != nil {
		t.Fatal(err)
	}
	status, err := s.Status(context.Background())
	if err != nil || !status.Clean {
		t.Fatalf("second project status=%+v err=%v", status, err)
	}
}
