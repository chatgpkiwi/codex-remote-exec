package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

const defaultOutputLimit = 256 * 1024

type Result struct {
	Stdout, Stderr string
	Truncated      bool
}

type Runner interface {
	Init(context.Context, string) error
	Clone(context.Context, string, string) error
	Status(context.Context, string) (Status, error)
	Diff(context.Context, string, DiffView) (Diff, error)
	Commit(context.Context, string, string) (Commit, error)
}

type StatusEntry struct{ Index, Worktree, Path string }
type Status struct {
	Entries []StatusEntry
	Clean   bool
}

// DiffView selects a deliberately small, safe diff surface. It is never
// translated from caller-supplied Git flags, revisions, or paths.
type DiffView string

const (
	DiffWorkingTree DiffView = "working_tree"
	DiffStaged      DiffView = "staged"
)

func (v DiffView) Validate() error {
	if v != DiffWorkingTree && v != DiffStaged {
		return fmt.Errorf("%w: diff view must be working_tree or staged", domain.ErrValidation)
	}
	return nil
}

type Diff struct {
	View      DiffView
	Output    string
	Truncated bool
}

// Commit contains the identity Git assigned and normalized repository state
// immediately before and after the commit.
type Commit struct {
	ID, Summary   string
	Before, After Status
}

type CommandRunner struct {
	Command     string
	Timeout     time.Duration
	OutputLimit int
	Env         []string
}

func (r CommandRunner) run(ctx context.Context, args ...string) (Result, error) {
	result, err := r.runBounded(ctx, args...)
	if result.Truncated {
		return result, fmt.Errorf("%w: git output exceeded limit", domain.ErrGit)
	}
	return result, err
}

func (r CommandRunner) runBounded(ctx context.Context, args ...string) (Result, error) {
	if r.Command == "" {
		r.Command = "git"
	}
	if r.Timeout <= 0 {
		r.Timeout = 2 * time.Minute
	}
	if r.OutputLimit <= 0 {
		r.OutputLimit = defaultOutputLimit
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Command, args...)
	if r.Env != nil {
		cmd.Env = r.Env
	}
	var out, stderr limitedBuffer
	out.limit, stderr.limit = r.OutputLimit, r.OutputLimit
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Result{}, fmt.Errorf("%w: git %s", domain.ErrTimeout, args[0])
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return Result{}, context.Canceled
	}
	result := Result{Stdout: out.String(), Stderr: stderr.String()}
	result.Truncated = out.truncated || stderr.truncated
	if err != nil {
		return result, fmt.Errorf("%w: git %s: %s", domain.ErrGit, args[0], sanitize(result.Stderr))
	}
	return result, nil
}

func (r CommandRunner) Init(ctx context.Context, path string) error {
	_, err := r.run(ctx, "init", "--", path)
	return err
}
func (r CommandRunner) Clone(ctx context.Context, url, path string) error {
	_, err := r.run(ctx, "clone", "--", url, path)
	return err
}
func (r CommandRunner) Status(ctx context.Context, path string) (Status, error) {
	result, err := r.run(ctx, "-C", path, "status", "--porcelain=v1")
	if err != nil {
		return Status{}, err
	}
	return parseStatus(result.Stdout)
}

func (r CommandRunner) Diff(ctx context.Context, path string, view DiffView) (Diff, error) {
	if err := view.Validate(); err != nil {
		return Diff{}, err
	}
	args := []string{"-C", path, "diff", "--no-ext-diff", "--"}
	if view == DiffStaged {
		args = []string{"-C", path, "diff", "--cached", "--no-ext-diff", "--"}
	}
	result, err := r.runBounded(ctx, args...)
	if err != nil {
		return Diff{}, err
	}
	if result.Truncated && result.Stderr != "" {
		return Diff{}, fmt.Errorf("%w: git diff diagnostics exceeded limit", domain.ErrGit)
	}
	return Diff{View: view, Output: result.Stdout, Truncated: result.Truncated}, nil
}

func (r CommandRunner) Commit(ctx context.Context, path, message string) (Commit, error) {
	if strings.TrimSpace(message) == "" {
		return Commit{}, fmt.Errorf("%w: commit message is required", domain.ErrValidation)
	}
	before, err := r.Status(ctx, path)
	if err != nil {
		return Commit{}, err
	}
	if !hasStagedChanges(before) {
		return Commit{}, fmt.Errorf("%w: no staged changes to commit", domain.ErrValidation)
	}
	if _, err = r.run(ctx, "-C", path, "commit", "-m", message); err != nil {
		return Commit{}, err
	}
	id, err := r.run(ctx, "-C", path, "rev-parse", "HEAD")
	if err != nil {
		return Commit{}, err
	}
	summary, err := r.run(ctx, "-C", path, "show", "-s", "--format=%s", "HEAD")
	if err != nil {
		return Commit{}, err
	}
	after, err := r.Status(ctx, path)
	if err != nil {
		return Commit{}, err
	}
	return Commit{ID: strings.TrimSpace(id.Stdout), Summary: strings.TrimSpace(summary.Stdout), Before: before, After: after}, nil
}

func hasStagedChanges(status Status) bool {
	for _, entry := range status.Entries {
		if entry.Index != " " && entry.Index != "?" {
			return true
		}
	}
	return false
}

func parseStatus(value string) (Status, error) {
	var s Status
	for _, line := range strings.Split(strings.TrimSuffix(value, "\n"), "\n") {
		if line == "" {
			continue
		}
		if len(line) < 4 {
			return Status{}, fmt.Errorf("%w: malformed status output", domain.ErrGit)
		}
		path := line[3:]
		if strings.Contains(path, " -> ") {
			path = strings.SplitN(path, " -> ", 2)[1]
		}
		s.Entries = append(s.Entries, StatusEntry{Index: string(line[0]), Worktree: string(line[1]), Path: path})
	}
	s.Clean = len(s.Entries) == 0
	return s, nil
}

func sanitize(value string) string {
	value = strings.TrimSpace(value)
	value = regexp.MustCompile(`://[^/@\s]+:[^/@\s]+@`).ReplaceAllString(value, "://<redacted>@")
	if len(value) > 1024 {
		value = value[:1024] + "…"
	}
	return value
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Len() int       { return b.buf.Len() }
func (b *limitedBuffer) String() string { return b.buf.String() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}
