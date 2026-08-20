package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

func ts(t time.Time) string               { return t.UTC().Format(time.RFC3339Nano) }
func parseTS(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }
func ptrString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	x := v.String
	return &x
}
func ptrTime(v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, e := parseTS(v.String)
	return &t, e
}
func mapErr(err error) error {
	if err == sql.ErrNoRows {
		return fmt.Errorf("%w: %v", domain.ErrNotFound, err)
	}
	return err
}

type Projects struct{ db *DB }

func (r Projects) Create(ctx context.Context, p domain.Project) error {
	if err := domain.ValidateNonEmpty(p.ID, "project id"); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO projects(id,name,slug,repo_path,repo_url,default_agent,default_reasoning_effort,created_at,updated_at,archived_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, p.ID, p.Name, p.Slug, p.RepoPath, p.RepoURL, p.DefaultAgent, p.DefaultReasoningEffort, ts(p.CreatedAt), ts(p.UpdatedAt), nullableTime(p.ArchivedAt))
	return err
}
func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}
func (r Projects) scan(row *sql.Row) (domain.Project, error) {
	var p domain.Project
	var ru, da, dr, ar sql.NullString
	var c, u string
	err := row.Scan(&p.ID, &p.Name, &p.Slug, &p.RepoPath, &ru, &da, &dr, &c, &u, &ar)
	if err != nil {
		return p, mapErr(err)
	}
	p.RepoURL = ptrString(ru)
	p.DefaultAgent = ptrString(da)
	p.DefaultReasoningEffort = ptrString(dr)
	var e error
	p.CreatedAt, e = parseTS(c)
	if e != nil {
		return p, e
	}
	p.UpdatedAt, e = parseTS(u)
	if e != nil {
		return p, e
	}
	p.ArchivedAt, e = ptrTime(ar)
	return p, e
}
func (r Projects) Get(ctx context.Context, id string) (domain.Project, error) {
	return r.scan(r.db.QueryRowContext(ctx, `SELECT id,name,slug,repo_path,repo_url,default_agent,default_reasoning_effort,created_at,updated_at,archived_at FROM projects WHERE id=?`, id))
}
func (r Projects) GetBySlug(ctx context.Context, slug string) (domain.Project, error) {
	return r.scan(r.db.QueryRowContext(ctx, `SELECT id,name,slug,repo_path,repo_url,default_agent,default_reasoning_effort,created_at,updated_at,archived_at FROM projects WHERE slug=?`, slug))
}
func (r Projects) List(ctx context.Context) ([]domain.Project, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,slug,repo_path,repo_url,default_agent,default_reasoning_effort,created_at,updated_at,archived_at FROM projects ORDER BY name,slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Project
	for rows.Next() {
		var p domain.Project
		var ru, da, dr, ar sql.NullString
		var c, u string
		if err := rows.Scan(&p.ID, &p.Name, &p.Slug, &p.RepoPath, &ru, &da, &dr, &c, &u, &ar); err != nil {
			return nil, err
		}
		p.RepoURL = ptrString(ru)
		p.DefaultAgent = ptrString(da)
		p.DefaultReasoningEffort = ptrString(dr)
		p.CreatedAt, err = parseTS(c)
		if err != nil {
			return nil, err
		}
		p.UpdatedAt, err = parseTS(u)
		if err != nil {
			return nil, err
		}
		p.ArchivedAt, err = ptrTime(ar)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (r Projects) Update(ctx context.Context, p domain.Project) error {
	res, err := r.db.ExecContext(ctx, `UPDATE projects SET name=?,slug=?,repo_path=?,repo_url=?,default_agent=?,default_reasoning_effort=?,updated_at=?,archived_at=? WHERE id=?`, p.Name, p.Slug, p.RepoPath, p.RepoURL, p.DefaultAgent, p.DefaultReasoningEffort, ts(p.UpdatedAt), nullableTime(p.ArchivedAt), p.ID)
	if err == nil {
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("%w: project %s", domain.ErrNotFound, p.ID)
		}
	}
	return err
}

type Chats struct{ db *DB }

func (r Chats) Create(ctx context.Context, c domain.Chat) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO chats(id,project_id,title,agent_name,reasoning_effort,backend_thread_id,status,created_at,updated_at,reset_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, c.ID, c.ProjectID, c.Title, nullableString(c.AgentName), nullableReasoning(c.ReasoningEffort), c.BackendThreadID, c.Status, ts(c.CreatedAt), ts(c.UpdatedAt), nullableTime(c.ResetAt))
	return err
}
func (r Chats) scan(row *sql.Row) (domain.Chat, error) {
	var c domain.Chat
	var title, agent, reasoning, thread, reset sql.NullString
	var created, updated string
	err := row.Scan(&c.ID, &c.ProjectID, &title, &agent, &reasoning, &thread, &c.Status, &created, &updated, &reset)
	if err != nil {
		return c, mapErr(err)
	}
	c.Title = title.String
	c.AgentName = agent.String
	c.ReasoningEffort = domain.ReasoningEffort(reasoning.String)
	c.BackendThreadID = ptrString(thread)
	var e error
	c.CreatedAt, e = parseTS(created)
	if e != nil {
		return c, e
	}
	c.UpdatedAt, e = parseTS(updated)
	if e != nil {
		return c, e
	}
	c.ResetAt, e = ptrTime(reset)
	return c, e
}
func (r Chats) Get(ctx context.Context, id string) (domain.Chat, error) {
	return r.scan(r.db.QueryRowContext(ctx, `SELECT id,project_id,title,agent_name,reasoning_effort,backend_thread_id,status,created_at,updated_at,reset_at FROM chats WHERE id=?`, id))
}
func (r Chats) ListByProject(ctx context.Context, pid string) ([]domain.Chat, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,project_id,title,agent_name,reasoning_effort,backend_thread_id,status,created_at,updated_at,reset_at FROM chats WHERE project_id=? ORDER BY updated_at DESC`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Chat
	for rows.Next() {
		var c domain.Chat
		var title, agent, reasoning, thread, reset sql.NullString
		var created, updated string
		if err := rows.Scan(&c.ID, &c.ProjectID, &title, &agent, &reasoning, &thread, &c.Status, &created, &updated, &reset); err != nil {
			return nil, err
		}
		c.Title = title.String
		c.AgentName = agent.String
		c.ReasoningEffort = domain.ReasoningEffort(reasoning.String)
		c.BackendThreadID = ptrString(thread)
		c.CreatedAt, err = parseTS(created)
		if err != nil {
			return nil, err
		}
		c.UpdatedAt, err = parseTS(updated)
		if err != nil {
			return nil, err
		}
		c.ResetAt, err = ptrTime(reset)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (r Chats) Update(ctx context.Context, c domain.Chat) error {
	res, err := r.db.ExecContext(ctx, `UPDATE chats SET title=?,agent_name=?,reasoning_effort=?,backend_thread_id=?,status=?,updated_at=?,reset_at=? WHERE id=?`, c.Title, nullableString(c.AgentName), nullableReasoning(c.ReasoningEffort), c.BackendThreadID, c.Status, ts(c.UpdatedAt), nullableTime(c.ResetAt), c.ID)
	if err == nil {
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("%w: chat %s", domain.ErrNotFound, c.ID)
		}
	}
	return err
}

type Invocations struct{ db *DB }

func (r Invocations) Create(ctx context.Context, i domain.Invocation) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO invocations(id,project_id,chat_id,agent_name,reasoning_effort,request_text,response_summary,status,started_at,finished_at,error_text) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, i.ID, i.ProjectID, i.ChatID, i.AgentName, i.ReasoningEffort, i.RequestText, i.ResponseSummary, i.Status, ts(i.StartedAt), nullableTime(i.FinishedAt), i.ErrorText)
	return err
}
func (r Invocations) Get(ctx context.Context, id string) (domain.Invocation, error) {
	var i domain.Invocation
	var response, finished, errors sql.NullString
	var started string
	err := r.db.QueryRowContext(ctx, `SELECT id,project_id,chat_id,agent_name,reasoning_effort,request_text,response_summary,status,started_at,finished_at,error_text FROM invocations WHERE id=?`, id).Scan(&i.ID, &i.ProjectID, &i.ChatID, &i.AgentName, &i.ReasoningEffort, &i.RequestText, &response, &i.Status, &started, &finished, &errors)
	if err != nil {
		return i, mapErr(err)
	}
	i.ResponseSummary = ptrString(response)
	i.ErrorText = ptrString(errors)
	i.StartedAt, err = parseTS(started)
	if err != nil {
		return i, err
	}
	i.FinishedAt, err = ptrTime(finished)
	return i, err
}
func (r Invocations) Finish(ctx context.Context, id string, at time.Time, response *string) error {
	return r.end(ctx, id, at, response, nil, domain.InvocationSucceeded)
}
func (r Invocations) Fail(ctx context.Context, id string, at time.Time, message string) error {
	return r.end(ctx, id, at, nil, &message, domain.InvocationFailed)
}

// CompleteWithChat makes backend thread persistence and successful invocation
// completion inseparable. A failed commit is observable to callers, who must
// treat a returned backend identity as potentially not durable.
func (r Invocations) CompleteWithChat(ctx context.Context, id string, at time.Time, response string, chat domain.Chat) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE chats SET title=?,agent_name=?,reasoning_effort=?,backend_thread_id=?,status=?,updated_at=?,reset_at=? WHERE id=?`, chat.Title, nullableString(chat.AgentName), nullableReasoning(chat.ReasoningEffort), chat.BackendThreadID, chat.Status, ts(chat.UpdatedAt), nullableTime(chat.ResetAt), chat.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: chat %s", domain.ErrNotFound, chat.ID)
	}
	res, err = tx.ExecContext(ctx, `UPDATE invocations SET status=?,finished_at=?,response_summary=?,error_text=NULL WHERE id=? AND status=?`, domain.InvocationSucceeded, ts(at), response, id, domain.InvocationRunning)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: invocation %s", domain.ErrNotFound, id)
	}
	return tx.Commit()
}
func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func nullableReasoning(value domain.ReasoningEffort) any {
	if value == "" {
		return nil
	}
	return value
}
func (r Invocations) end(ctx context.Context, id string, at time.Time, response, errorText *string, status domain.InvocationStatus) error {
	res, err := r.db.ExecContext(ctx, `UPDATE invocations SET status=?,finished_at=?,response_summary=?,error_text=? WHERE id=? AND status=?`, status, ts(at), response, errorText, id, domain.InvocationRunning)
	if err == nil {
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("%w: invocation %s", domain.ErrNotFound, id)
		}
	}
	return err
}

type Settings struct{ db *DB }

func (r Settings) Get(ctx context.Context, key string) (string, error) {
	var v string
	err := r.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&v)
	if err != nil {
		return "", mapErr(err)
	}
	return v, nil
}
func (r Settings) Set(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
func (d *DB) Projects() Projects       { return Projects{d} }
func (d *DB) Chats() Chats             { return Chats{d} }
func (d *DB) Invocations() Invocations { return Invocations{d} }
func (d *DB) Settings() Settings       { return Settings{d} }
