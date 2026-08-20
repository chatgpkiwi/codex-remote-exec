package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/git"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type WorkspacePolicy struct{ Root string }

func (p WorkspacePolicy) root() (string, error) {
	r, err := filepath.Abs(filepath.Clean(p.Root))
	if err != nil {
		return "", fmt.Errorf("%w: invalid projects root", domain.ErrSecurity)
	}
	if st, err := os.Stat(r); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: projects root is unavailable", domain.ErrSecurity)
	}
	real, err := filepath.EvalSymlinks(r)
	if err != nil {
		return "", fmt.Errorf("%w: resolve projects root: %v", domain.ErrSecurity, err)
	}
	return real, nil
}
func (p WorkspacePolicy) Path(slug string) (string, error) {
	if !slugPattern.MatchString(slug) {
		return "", fmt.Errorf("%w: invalid project slug", domain.ErrValidation)
	}
	r, err := p.root()
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(r, slug)
	clean, err := filepath.Abs(filepath.Clean(candidate))
	if err != nil || filepath.Dir(clean) != r {
		return "", fmt.Errorf("%w: project path escapes root", domain.ErrSecurity)
	}
	if info, err := os.Lstat(candidate); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: project path is a symlink", domain.ErrSecurity)
	}
	return clean, nil
}
func (p WorkspacePolicy) ValidateExisting(path string) (string, error) {
	r, err := p.root()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("%w: invalid project path", domain.ErrSecurity)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("%w: project path unavailable", domain.ErrSecurity)
	}
	if real == r || !strings.HasPrefix(real, r+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: project path escapes root", domain.ErrSecurity)
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: project path is not a directory", domain.ErrSecurity)
	}
	return real, nil
}

type ProjectService struct {
	projects storage.ProjectRepository
	settings storage.SettingsRepository
	git      git.Runner
	policy   WorkspacePolicy
	mu       sync.Mutex
}

func NewProjectService(projects storage.ProjectRepository, settings storage.SettingsRepository, runner git.Runner, policy WorkspacePolicy) *ProjectService {
	return &ProjectService{projects: projects, settings: settings, git: runner, policy: policy}
}

type CreateProjectRequest struct{ Name, Slug, CloneURL string }

func (s *ProjectService) Create(ctx context.Context, req CreateProjectRequest) (domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := domain.ValidateNonEmpty(req.Name, "project name"); err != nil {
		return domain.Project{}, err
	}
	slug := req.Slug
	if slug == "" {
		slug = slugify(req.Name)
	}
	if !slugPattern.MatchString(slug) {
		return domain.Project{}, fmt.Errorf("%w: invalid project slug", domain.ErrValidation)
	}
	if _, err := s.projects.GetBySlug(ctx, slug); err == nil {
		return domain.Project{}, fmt.Errorf("%w: project slug %q already exists", domain.ErrValidation, slug)
	} else if !errors.Is(err, domain.ErrNotFound) {
		return domain.Project{}, err
	}
	path, err := s.policy.Path(slug)
	if err != nil {
		return domain.Project{}, err
	}
	if _, err = os.Lstat(path); err == nil {
		return domain.Project{}, fmt.Errorf("%w: workspace already exists", domain.ErrValidation)
	}
	created := false
	if req.CloneURL == "" {
		if err = os.Mkdir(path, 0700); err == nil {
			created = true
			err = s.git.Init(ctx, path)
		}
	} else {
		created = true
		err = s.git.Clone(ctx, req.CloneURL, path)
	}
	if err != nil {
		if created {
			_ = os.RemoveAll(path)
		}
		return domain.Project{}, err
	}
	now := time.Now().UTC()
	p := domain.Project{ID: newID("p"), Name: strings.TrimSpace(req.Name), Slug: slug, RepoPath: path, CreatedAt: now, UpdatedAt: now}
	if req.CloneURL != "" {
		p.RepoURL = &req.CloneURL
	}
	if err = s.projects.Create(ctx, p); err != nil {
		if created {
			_ = os.RemoveAll(path)
		}
		return domain.Project{}, fmt.Errorf("%w: save project: %v", domain.ErrPersistence, err)
	}
	return p, nil
}
func (s *ProjectService) List(ctx context.Context) ([]domain.Project, error) {
	return s.projects.List(ctx)
}
func (s *ProjectService) Select(ctx context.Context, idOrSlug string) (domain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.projects.Get(ctx, idOrSlug)
	if err != nil {
		p, err = s.projects.GetBySlug(ctx, idOrSlug)
	}
	if err != nil {
		return domain.Project{}, err
	}
	if !p.Available() {
		return domain.Project{}, fmt.Errorf("%w: project is archived", domain.ErrValidation)
	}
	canonical, err := s.policy.ValidateExisting(p.RepoPath)
	if err != nil {
		return domain.Project{}, err
	}
	if _, err = s.git.Status(ctx, canonical); err != nil {
		return domain.Project{}, fmt.Errorf("%w: project is not a usable git repository: %v", domain.ErrGit, err)
	}
	if err = s.settings.Set(ctx, "active_project_id", p.ID); err != nil {
		return domain.Project{}, fmt.Errorf("%w: save active project: %v", domain.ErrPersistence, err)
	}
	p.RepoPath = canonical
	return p, nil
}
func (s *ProjectService) Active(ctx context.Context) (domain.Project, error) {
	id, err := s.settings.Get(ctx, "active_project_id")
	if err != nil || id == "" {
		return domain.Project{}, domain.ErrNoActiveProject
	}
	p, err := s.projects.Get(ctx, id)
	if err != nil || !p.Available() {
		return domain.Project{}, domain.ErrNoActiveProject
	}
	canonical, err := s.policy.ValidateExisting(p.RepoPath)
	if err != nil {
		return domain.Project{}, domain.ErrNoActiveProject
	}
	p.RepoPath = canonical
	return p, nil
}

// Status returns the bounded, normalized Git status for the active project.
func (s *ProjectService) Status(ctx context.Context) (git.Status, error) {
	p, err := s.Active(ctx)
	if err != nil {
		return git.Status{}, err
	}
	status, err := s.git.Status(ctx, p.RepoPath)
	if err != nil {
		return git.Status{}, err
	}
	return status, nil
}

// Diff returns a bounded working-tree or staged diff for the active project.
// The view is a closed enum; callers cannot supply revisions, paths, or flags.
func (s *ProjectService) Diff(ctx context.Context, view git.DiffView) (git.Diff, error) {
	p, err := s.Active(ctx)
	if err != nil {
		return git.Diff{}, err
	}
	return s.git.Diff(ctx, p.RepoPath, view)
}

// Commit creates a commit from changes already staged in the active project.
// It intentionally does not stage anything itself.
func (s *ProjectService) Commit(ctx context.Context, message string) (git.Commit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := domain.ValidateNonEmpty(message, "commit message"); err != nil {
		return git.Commit{}, err
	}
	p, err := s.Active(ctx)
	if err != nil {
		return git.Commit{}, err
	}
	return s.git.Commit(ctx, p.RepoPath, message)
}
func slugify(name string) string {
	value := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
func newID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}
