// Package mcp exposes the application's stable MCP tool surface.
// It deliberately contains all SDK-specific types; application services remain
// transport independent.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/app"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/git"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxIdentifierLength = 128

// Services is the application's transport-facing composition boundary.
type Services struct {
	Projects *app.ProjectService
	Chats    *app.ChatService
	Agents   *app.AgentService
	Tasks    *app.TaskService
	// AuthScopes annotates every tool for ChatGPT OAuth linking. Enforcement
	// remains in HTTP authentication middleware, not tool handlers.
	AuthScopes []string
}

func NewServer(services Services, logger *slog.Logger) (*mcp.Server, error) {
	if services.Projects == nil || services.Chats == nil || services.Agents == nil || services.Tasks == nil {
		return nil, fmt.Errorf("%w: MCP services are required", domain.ErrValidation)
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "codex-remote-exec", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: "Manage Git-backed coding projects, chats, agent settings, and coding tasks. Select a project before chat, task, or Git operations.",
		Logger:       logger,
	})
	registerTools(s, services, logger)
	return s, nil
}

type emptyInput struct{}
type projectCreateInput struct {
	Name     string `json:"name" jsonschema:"Human-readable project name."`
	Slug     string `json:"slug,omitempty" jsonschema:"Optional lowercase project slug; defaults from name."`
	CloneURL string `json:"clone_url,omitempty" jsonschema:"Optional Git clone URL. Omit to initialize an empty repository."`
}
type projectSelectInput struct {
	IDOrSlug string `json:"id_or_slug" jsonschema:"Project ID or slug to make active."`
}
type chatCreateInput struct {
	Title           string `json:"title,omitempty" jsonschema:"Optional chat title."`
	AgentName       string `json:"agent_name,omitempty" jsonschema:"Optional configured agent override."`
	ReasoningEffort string `json:"reasoning_effort,omitempty" jsonschema:"Optional reasoning override: low, medium, or high."`
}
type chatIDInput struct {
	ChatID string `json:"chat_id" jsonschema:"Chat ID in the active project."`
}
type chatResetInput struct {
	ChatID string `json:"chat_id,omitempty" jsonschema:"Optional chat ID; defaults to the active chat."`
}
type settingInput struct {
	Scope           string `json:"scope" jsonschema:"Scope to read or change: global, project, or chat."`
	AgentName       string `json:"agent_name,omitempty" jsonschema:"Configured enabled agent name, required for agent_set."`
	ReasoningEffort string `json:"reasoning_effort,omitempty" jsonschema:"Reasoning effort (low, medium, or high), required for reasoning_set."`
}
type taskRunInput struct {
	Prompt          string `json:"prompt" jsonschema:"Coding request for the selected agent."`
	ChatID          string `json:"chat_id,omitempty" jsonschema:"Optional active-project chat ID; defaults to active chat."`
	AgentName       string `json:"agent_name,omitempty" jsonschema:"Optional one-task configured agent override."`
	ReasoningEffort string `json:"reasoning_effort,omitempty" jsonschema:"Optional one-task reasoning override: low, medium, or high."`
}
type gitDiffInput struct {
	View string `json:"view,omitempty" jsonschema:"Diff view: working_tree (default) or staged; staged compares the index to HEAD."`
}
type gitCommitInput struct {
	Message string `json:"message" jsonschema:"Non-empty commit message. Only changes already staged in the active project are committed."`
}

func registerTools(s *mcp.Server, sv Services, logger *slog.Logger) {
	tool := func(name, title, description string, readOnly, destructive, openWorld bool) *mcp.Tool {
		t := &mcp.Tool{
			Name:        name,
			Title:       title,
			Description: description,
			Annotations: &mcp.ToolAnnotations{
				ReadOnlyHint:    readOnly,
				DestructiveHint: boolPointer(destructive),
				OpenWorldHint:   boolPointer(openWorld),
			},
		}
		if len(sv.AuthScopes) > 0 {
			t.Meta = mcp.Meta{"securitySchemes": []any{map[string]any{"type": "oauth2", "scopes": sv.AuthScopes}}}
		}
		return t
	}
	addTool(logger, s, tool("project_create", "Create project", "Create a new project as a safely contained Git repository, optionally cloning a Git URL.", false, false, true), func(ctx context.Context, _ *mcp.CallToolRequest, in projectCreateInput) (*mcp.CallToolResult, map[string]any, error) {
		if err := requireLength(in.Name, "name", 256); err != nil {
			return failure(err)
		}
		if err := optionalLength(in.Slug, "slug", 64); err != nil {
			return failure(err)
		}
		if err := optionalLength(in.CloneURL, "clone_url", 4096); err != nil {
			return failure(err)
		}
		p, err := sv.Projects.Create(ctx, app.CreateProjectRequest{Name: in.Name, Slug: in.Slug, CloneURL: in.CloneURL})
		return result("Project created.", map[string]any{"project": projectValue(p)}, err)
	})
	addTool(logger, s, tool("project_list", "List projects", "List all known projects.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		ps, err := sv.Projects.List(ctx)
		return result("Projects listed.", map[string]any{"projects": projectsValue(ps)}, err)
	})
	addTool(logger, s, tool("project_select", "Select project", "Select an existing project by ID or slug.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in projectSelectInput) (*mcp.CallToolResult, map[string]any, error) {
		if err := requireIdentifier(in.IDOrSlug, "id_or_slug"); err != nil {
			return failure(err)
		}
		p, err := sv.Projects.Select(ctx, in.IDOrSlug)
		return stateResult(ctx, sv, "Active project changed.", map[string]any{"project": projectValue(p)}, err)
	})
	addTool(logger, s, tool("project_get_active", "Get active project", "Return the currently active project.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		p, err := sv.Projects.Active(ctx)
		return result("Active project returned.", map[string]any{"project": projectValue(p)}, err)
	})
	addTool(logger, s, tool("chat_create", "Create chat", "Create and select a new chat in the active project.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in chatCreateInput) (*mcp.CallToolResult, map[string]any, error) {
		selection, err := selection(in.AgentName, in.ReasoningEffort)
		if err != nil {
			return failure(err)
		}
		c, err := sv.Chats.Create(ctx, app.CreateChatRequest{Title: in.Title, Selection: selection})
		return stateResult(ctx, sv, "Chat created.", map[string]any{"chat": chatValue(c)}, err)
	})
	addTool(logger, s, tool("chat_list", "List chats", "List chats in the active project.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		cs, err := sv.Chats.List(ctx)
		return result("Chats listed.", map[string]any{"chats": chatsValue(cs)}, err)
	})
	addTool(logger, s, tool("chat_select", "Select chat", "Select an active chat in the active project.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in chatIDInput) (*mcp.CallToolResult, map[string]any, error) {
		if err := requireIdentifier(in.ChatID, "chat_id"); err != nil {
			return failure(err)
		}
		c, err := sv.Chats.Select(ctx, in.ChatID)
		return stateResult(ctx, sv, "Active chat changed.", map[string]any{"chat": chatValue(c)}, err)
	})
	addTool(logger, s, tool("chat_reset", "Reset chat", "Abandon a chat while preserving its audit history, then create and select a fresh chat.", false, true, false), func(ctx context.Context, _ *mcp.CallToolRequest, in chatResetInput) (*mcp.CallToolResult, map[string]any, error) {
		id := in.ChatID
		if id == "" {
			c, err := sv.Chats.Active(ctx)
			if err != nil {
				return failure(err)
			}
			id = c.ID
		}
		old, fresh, err := sv.Chats.Reset(ctx, id)
		return stateResult(ctx, sv, "Chat reset.", map[string]any{"abandoned_chat": chatValue(old), "chat": chatValue(fresh)}, err)
	})
	addTool(logger, s, tool("chat_get_active", "Get active chat", "Return the active chat in the active project.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		c, err := sv.Chats.Active(ctx)
		return result("Active chat returned.", map[string]any{"chat": chatValue(c)}, err)
	})
	addTool(logger, s, tool("agent_list", "List agents", "List enabled configured coding agents and their capabilities.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		return result("Agents listed.", map[string]any{"agents": agentsValue(sv.Agents.ListAgents())}, nil)
	})
	addTool(logger, s, tool("agent_set", "Set agent", "Set the selected agent at global, active-project, or active-chat scope.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in settingInput) (*mcp.CallToolResult, map[string]any, error) {
		if err := requireIdentifier(in.AgentName, "agent_name"); err != nil {
			return failure(err)
		}
		return setAgent(ctx, sv, in.Scope, in.AgentName)
	})
	addTool(logger, s, tool("agent_get", "Get agent", "Get the selected agent and resolved state at global, active-project, or active-chat scope.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in settingInput) (*mcp.CallToolResult, map[string]any, error) {
		return getSetting(ctx, sv, in.Scope, true)
	})
	addTool(logger, s, tool("reasoning_set", "Set reasoning effort", "Set reasoning effort (low, medium, or high) at global, active-project, or active-chat scope.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in settingInput) (*mcp.CallToolResult, map[string]any, error) {
		effort := domain.ReasoningEffort(in.ReasoningEffort)
		if err := effort.Validate(); err != nil {
			return failure(err)
		}
		return setReasoning(ctx, sv, in.Scope, effort)
	})
	addTool(logger, s, tool("reasoning_get", "Get reasoning effort", "Get reasoning effort and resolved state at global, active-project, or active-chat scope.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in settingInput) (*mcp.CallToolResult, map[string]any, error) {
		return getSetting(ctx, sv, in.Scope, false)
	})
	addTool(logger, s, tool("task_run", "Run coding task", "Run a coding request in the active project and chat. Reuses the chat backend thread when supported.", false, true, true), func(ctx context.Context, _ *mcp.CallToolRequest, in taskRunInput) (*mcp.CallToolResult, map[string]any, error) {
		sel, err := selection(in.AgentName, in.ReasoningEffort)
		if err != nil {
			return failure(err)
		}
		r, err := sv.Tasks.Run(ctx, app.RunTaskRequest{Prompt: in.Prompt, ChatID: in.ChatID, Selection: sel})
		return result("Task completed.", taskValue(r), err)
	})
	addTool(logger, s, tool("git_status", "Get Git status", "Return concise Git status for the active project's repository.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		status, err := sv.Projects.Status(ctx)
		return result("Git status returned.", map[string]any{"git_status": statusValue(status)}, err)
	})
	addTool(logger, s, tool("git_diff", "Get Git diff", "Return a bounded working-tree or staged Git diff for the active project. It accepts no paths, revisions, or flags.", true, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in gitDiffInput) (*mcp.CallToolResult, map[string]any, error) {
		view := git.DiffView(in.View)
		if view == "" {
			view = git.DiffWorkingTree
		}
		diff, err := sv.Projects.Diff(ctx, view)
		return result("Git diff returned.", map[string]any{"git_diff": diffValue(diff)}, err)
	})
	addTool(logger, s, tool("git_commit", "Commit staged changes", "Commit only already-staged changes in the active project. It never stages files, bypasses hooks, or pushes.", false, false, false), func(ctx context.Context, _ *mcp.CallToolRequest, in gitCommitInput) (*mcp.CallToolResult, map[string]any, error) {
		if err := requireLength(in.Message, "message", 4096); err != nil {
			return failure(err)
		}
		commit, err := sv.Projects.Commit(ctx, in.Message)
		return stateResult(ctx, sv, "Git commit created.", map[string]any{"git_commit": commitValue(commit)}, err)
	})
}

func boolPointer(value bool) *bool { return &value }

func addTool[In any](logger *slog.Logger, server *mcp.Server, definition *mcp.Tool, handler mcp.ToolHandlerFor[In, map[string]any]) {
	mcp.AddTool(server, definition, func(ctx context.Context, request *mcp.CallToolRequest, input In) (*mcp.CallToolResult, map[string]any, error) {
		started := time.Now()
		result, output, err := handler(ctx, request, input)
		attrs := []any{"tool", definition.Name, "duration_ms", time.Since(started).Milliseconds(), "success", err == nil && (result == nil || !result.IsError)}
		attrs = append(attrs, stateLogAttrs(output)...)
		logger.InfoContext(ctx, "MCP tool call", attrs...)
		return result, output, err
	})
}

func stateLogAttrs(output map[string]any) []any {
	if output == nil {
		return nil
	}
	attrs := make([]any, 0, 10)
	for _, item := range []struct{ key, attr string }{{"project", "project_id"}, {"chat", "chat_id"}, {"invocation", "invocation_id"}} {
		if value, ok := output[item.key].(map[string]any); ok {
			if id, ok := value["id"].(string); ok && id != "" {
				attrs = append(attrs, item.attr, id)
			}
		}
	}
	for _, item := range []struct{ key, attr string }{{"agent", "agent"}, {"reasoning_effort", "reasoning_effort"}} {
		if value, ok := output[item.key].(string); ok && value != "" {
			attrs = append(attrs, item.attr, value)
		}
	}
	return attrs
}

func failure(err error) (*mcp.CallToolResult, map[string]any, error) {
	return result("Request failed.", nil, err)
}
func result(summary string, values map[string]any, err error) (*mcp.CallToolResult, map[string]any, error) {
	if err != nil {
		code := errorCode(err)
		out := map[string]any{"ok": false, "summary": "Request failed.", "error": map[string]any{"code": code, "message": safeMessage(err)}}
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Request failed (" + code + "): " + safeMessage(err)}}, StructuredContent: out}, out, nil
	}
	out := map[string]any{"ok": true, "summary": summary}
	for k, v := range values {
		out[k] = v
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: summary}}, StructuredContent: out}, out, nil
}

func requireIdentifier(value, field string) error {
	if err := requireLength(value, field, maxIdentifierLength); err != nil {
		return err
	}
	return nil
}
func requireLength(value, field string, max int) error {
	if strings.TrimSpace(value) == "" || len(value) > max {
		return fmt.Errorf("%w: %s must be between 1 and %d bytes", domain.ErrValidation, field, max)
	}
	return nil
}
func optionalLength(value, field string, max int) error {
	if value != "" && len(value) > max {
		return fmt.Errorf("%w: %s exceeds %d bytes", domain.ErrValidation, field, max)
	}
	return nil
}
func selection(agent, reasoning string) (domain.Selection, error) {
	var out domain.Selection
	if agent != "" {
		if err := requireIdentifier(agent, "agent_name"); err != nil {
			return out, err
		}
		out.AgentName = &agent
	}
	if reasoning != "" {
		e := domain.ReasoningEffort(reasoning)
		if err := e.Validate(); err != nil {
			return out, err
		}
		out.ReasoningEffort = &e
	}
	return out, nil
}

func errorCode(err error) string {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return "validation_error"
	case errors.Is(err, domain.ErrNoActiveProject):
		return "no_active_project"
	case errors.Is(err, domain.ErrNoActiveChat):
		return "no_active_chat"
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, domain.ErrUnknownAgent):
		return "unknown_agent"
	case errors.Is(err, domain.ErrUnsupportedCapability):
		return "unsupported_capability"
	case errors.Is(err, domain.ErrTimeout):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, domain.ErrSecurity):
		return "security_violation"
	case errors.Is(err, domain.ErrGit):
		return "git_failure"
	case errors.Is(err, domain.ErrPersistence):
		return "persistence_failure"
	case errors.Is(err, domain.ErrBackend):
		return "backend_failure"
	case errors.Is(err, domain.ErrInvalidState):
		return "invalid_state"
	default:
		return "internal_error"
	}
}
func safeMessage(err error) string { return strings.TrimSpace(err.Error()) }

func setAgent(ctx context.Context, sv Services, scope, name string) (*mcp.CallToolResult, map[string]any, error) {
	switch scope {
	case "global":
		err := sv.Agents.SetGlobalAgent(ctx, name)
		return stateResult(ctx, sv, "Global agent updated.", nil, err)
	case "project":
		p, err := sv.Projects.Active(ctx)
		if err != nil {
			return failure(err)
		}
		p, err = sv.Agents.SetProjectAgent(ctx, p.ID, name)
		return stateResult(ctx, sv, "Project agent updated.", map[string]any{"project": projectValue(p)}, err)
	case "chat":
		c, err := sv.Chats.Active(ctx)
		if err != nil {
			return failure(err)
		}
		c, err = sv.Agents.SetChatAgent(ctx, c.ID, name)
		return stateResult(ctx, sv, "Chat agent updated.", map[string]any{"chat": chatValue(c)}, err)
	default:
		return failure(fmt.Errorf("%w: scope must be global, project, or chat", domain.ErrValidation))
	}
}

func setReasoning(ctx context.Context, sv Services, scope string, effort domain.ReasoningEffort) (*mcp.CallToolResult, map[string]any, error) {
	switch scope {
	case "global":
		err := sv.Agents.SetGlobalReasoning(ctx, effort)
		return stateResult(ctx, sv, "Global reasoning updated.", nil, err)
	case "project":
		p, err := sv.Projects.Active(ctx)
		if err != nil {
			return failure(err)
		}
		p, err = sv.Agents.SetProjectReasoning(ctx, p.ID, effort)
		return stateResult(ctx, sv, "Project reasoning updated.", map[string]any{"project": projectValue(p)}, err)
	case "chat":
		c, err := sv.Chats.Active(ctx)
		if err != nil {
			return failure(err)
		}
		c, err = sv.Agents.SetChatReasoning(ctx, c.ID, effort)
		return stateResult(ctx, sv, "Chat reasoning updated.", map[string]any{"chat": chatValue(c)}, err)
	default:
		return failure(fmt.Errorf("%w: scope must be global, project, or chat", domain.ErrValidation))
	}
}

func getSetting(ctx context.Context, sv Services, scope string, agent bool) (*mcp.CallToolResult, map[string]any, error) {
	globalAgent, globalEffort, err := sv.Agents.GetGlobal(ctx)
	if err != nil {
		return failure(err)
	}
	values := map[string]any{"scope": scope, "agent": globalAgent, "reasoning_effort": string(globalEffort)}
	if scope == "global" {
		return result("Global settings returned.", values, nil)
	}
	p, err := sv.Projects.Active(ctx)
	if err != nil {
		return failure(err)
	}
	values["project"] = projectValue(p)
	if scope == "project" {
		if agent && p.DefaultAgent != nil {
			values["agent"] = *p.DefaultAgent
		}
		if !agent && p.DefaultReasoningEffort != nil {
			values["reasoning_effort"] = *p.DefaultReasoningEffort
		}
		return result("Project settings returned.", values, nil)
	}
	if scope != "chat" {
		return failure(fmt.Errorf("%w: scope must be global, project, or chat", domain.ErrValidation))
	}
	c, err := sv.Chats.Active(ctx)
	if err != nil {
		return failure(err)
	}
	values["chat"] = chatValue(c)
	resolvedAgent, resolvedEffort, err := sv.Agents.Resolve(ctx, p, c, domain.Selection{})
	if err != nil {
		return failure(err)
	}
	values["agent"], values["reasoning_effort"] = resolvedAgent, string(resolvedEffort)
	return result("Chat settings returned.", values, nil)
}

func stateResult(ctx context.Context, sv Services, summary string, values map[string]any, err error) (*mcp.CallToolResult, map[string]any, error) {
	if err != nil {
		return result(summary, values, err)
	}
	if values == nil {
		values = map[string]any{}
	}
	if p, e := sv.Projects.Active(ctx); e == nil {
		values["active_project"] = projectValue(p)
	}
	if c, e := sv.Chats.Active(ctx); e == nil {
		values["active_chat"] = chatValue(c)
	}
	if a, r, e := sv.Agents.GetGlobal(ctx); e == nil {
		values["global_agent"], values["global_reasoning_effort"] = a, string(r)
	}
	return result(summary, values, nil)
}

func projectValue(p domain.Project) map[string]any {
	out := map[string]any{"id": p.ID, "name": p.Name, "slug": p.Slug, "archived": !p.Available()}
	if p.DefaultAgent != nil {
		out["default_agent"] = *p.DefaultAgent
	}
	if p.DefaultReasoningEffort != nil {
		out["default_reasoning_effort"] = *p.DefaultReasoningEffort
	}
	return out
}
func projectsValue(ps []domain.Project) []map[string]any {
	out := make([]map[string]any, 0, len(ps))
	for _, p := range ps {
		out = append(out, projectValue(p))
	}
	return out
}
func chatValue(c domain.Chat) map[string]any {
	out := map[string]any{"id": c.ID, "project_id": c.ProjectID, "title": c.Title, "status": string(c.Status)}
	if c.AgentName != "" {
		out["agent_name"] = c.AgentName
	}
	if c.ReasoningEffort != "" {
		out["reasoning_effort"] = string(c.ReasoningEffort)
	}
	return out
}
func chatsValue(cs []domain.Chat) []map[string]any {
	out := make([]map[string]any, 0, len(cs))
	for _, c := range cs {
		out = append(out, chatValue(c))
	}
	return out
}
func agentsValue(as []agents.CodingAgent) []map[string]any {
	out := make([]map[string]any, 0, len(as))
	for _, a := range as {
		caps := a.Capabilities(context.Background())
		out = append(out, map[string]any{"name": a.Name(), "capabilities": map[string]bool{"persistent_threads": caps.PersistentThreads, "reasoning_effort": caps.ReasoningEffort, "structured_output": caps.StructuredOutput, "streaming": caps.Streaming}})
	}
	return out
}
func taskValue(r app.TaskResult) map[string]any {
	return map[string]any{"project": projectValue(r.Project), "chat": chatValue(r.Chat), "invocation": map[string]any{"id": r.Invocation.ID, "status": string(r.Invocation.Status)}, "agent": r.Agent, "reasoning_effort": string(r.ReasoningEffort), "response": r.Response, "backend_metadata": r.BackendMetadata}
}
func statusValue(s git.Status) map[string]any {
	entries := make([]map[string]string, 0, len(s.Entries))
	for _, e := range s.Entries {
		entries = append(entries, map[string]string{"index": e.Index, "worktree": e.Worktree, "path": e.Path})
	}
	return map[string]any{"clean": s.Clean, "entries": entries}
}
func diffValue(d git.Diff) map[string]any {
	return map[string]any{"view": string(d.View), "output": d.Output, "truncated": d.Truncated}
}
func commitValue(c git.Commit) map[string]any {
	return map[string]any{"id": c.ID, "summary": c.Summary, "before_status": statusValue(c.Before), "after_status": statusValue(c.After)}
}
