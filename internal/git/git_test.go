package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

func TestParseStatus(t *testing.T) {
	s, err := parseStatus(" M changed.go\n?? new.txt\nR  old.txt -> new.txt\n")
	if err != nil || s.Clean || len(s.Entries) != 3 || s.Entries[2].Path != "new.txt" {
		t.Fatalf("status=%+v err=%v", s, err)
	}
	clean, err := parseStatus("")
	if err != nil || !clean.Clean {
		t.Fatalf("clean=%+v err=%v", clean, err)
	}
}

func TestCommandRunnerTimeoutAndOutputLimit(t *testing.T) {
	r := CommandRunner{Command: "/bin/sh", Timeout: 10 * time.Millisecond, OutputLimit: 100}
	_, err := r.run(context.Background(), "-c", "sleep 1")
	if !errors.Is(err, domain.ErrTimeout) {
		t.Fatalf("timeout error=%v", err)
	}
	r.Timeout = time.Second
	_, err = r.run(context.Background(), "-c", "printf '%s' '"+strings.Repeat("x", 1000)+"'")
	if !errors.Is(err, domain.ErrGit) {
		t.Fatalf("limit error=%v", err)
	}
	if !strings.Contains(err.Error(), "output exceeded") {
		t.Fatalf("unexpected limit error=%v", err)
	}
}

func TestCommandRunnerInitCloneAndStatus(t *testing.T) {
	r := CommandRunner{Timeout: time.Second}
	root := t.TempDir()
	source, destination := filepath.Join(root, "source"), filepath.Join(root, "destination")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	status, err := r.Status(context.Background(), source)
	if err != nil || !status.Clean {
		t.Fatalf("initial status=%+v err=%v", status, err)
	}
	if err := os.WriteFile(filepath.Join(source, "tracked-later.txt"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err = r.Status(context.Background(), source)
	if err != nil || status.Clean || len(status.Entries) != 1 || status.Entries[0].Path != "tracked-later.txt" {
		t.Fatalf("changed status=%+v err=%v", status, err)
	}
	if err := r.Clone(context.Background(), source, destination); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(destination, ".git")); err != nil {
		t.Fatalf("clone missing git metadata: %v", err)
	}
}

func TestDiffViewsCommitAndBoundedOutput(t *testing.T) {
	r := CommandRunner{Timeout: 5 * time.Second}
	repo := newRepository(t, r)
	path := filepath.Join(repo, "unusual name [x].txt")
	if err := os.WriteFile(path, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	working, err := r.Diff(context.Background(), repo, DiffWorkingTree)
	if err != nil || working.Output != "" || working.Truncated {
		t.Fatalf("untracked working diff=%+v err=%v", working, err)
	}
	if err := runGit(repo, "add", "--", filepath.Base(path)); err != nil {
		t.Fatal(err)
	}
	staged, err := r.Diff(context.Background(), repo, DiffStaged)
	if err != nil || !strings.Contains(staged.Output, "unusual name [x].txt") {
		t.Fatalf("staged diff=%+v err=%v", staged, err)
	}
	commit, err := r.Commit(context.Background(), repo, "add unusual file")
	if err != nil || len(commit.ID) != 40 || commit.Summary != "add unusual file" || !commit.After.Clean {
		t.Fatalf("commit=%+v err=%v", commit, err)
	}
	if _, err := r.Commit(context.Background(), repo, "empty"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("empty commit err=%v", err)
	}
	if _, err := r.Commit(context.Background(), repo, " \n"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("empty message err=%v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x\n", 200)), 0600); err != nil {
		t.Fatal(err)
	}
	limited := CommandRunner{Timeout: 5 * time.Second, OutputLimit: 64}
	diff, err := limited.Diff(context.Background(), repo, DiffWorkingTree)
	if err != nil || !diff.Truncated || len(diff.Output) != 64 {
		t.Fatalf("limited diff=%+v err=%v", diff, err)
	}
}

func TestCommitHookFailure(t *testing.T) {
	r := CommandRunner{Timeout: 5 * time.Second}
	repo := newRepository(t, r)
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runGit(repo, "add", "--", "file.txt"); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(repo, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho hook rejected >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(context.Background(), repo, "must fail"); !errors.Is(err, domain.ErrGit) || !strings.Contains(err.Error(), "hook rejected") {
		t.Fatalf("hook error=%v", err)
	}
}

func newRepository(t *testing.T, r CommandRunner) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	if err := runGit(repo, "config", "user.name", "Test User"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(repo, "config", "user.email", "test@example.invalid"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func runGit(repo string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %w: %s", args, err, out)
	}
	return nil
}
