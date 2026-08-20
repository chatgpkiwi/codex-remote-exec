package mcp_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/app"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/git"
	transport "github.com/codex-remote-exec/codex-remote-exec/internal/mcp"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage/sqlite"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPAcceptanceAllMVPToolsAndRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	services, db := newServices(t, root)
	var logs bytes.Buffer
	server, err := transport.NewServer(services, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	client, closeSession := connect(t, server)
	defer closeSession()

	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 18 {
		t.Fatalf("tool discovery tools=%d err=%v", len(tools.Tools), err)
	}
	callOK(t, client, "project_create", map[string]any{"name": "MCP Project", "slug": "mcp-project"})
	callOK(t, client, "project_list", nil)
	callOK(t, client, "project_select", map[string]any{"id_or_slug": "mcp-project"})
	callOK(t, client, "project_get_active", nil)
	callOK(t, client, "agent_list", nil)
	callOK(t, client, "agent_set", map[string]any{"scope": "project", "agent_name": "fake"})
	callOK(t, client, "agent_get", map[string]any{"scope": "project"})
	callError(t, client, "reasoning_set", map[string]any{"scope": "chat", "reasoning_effort": "high"}, "no_active_chat")
	callOK(t, client, "chat_create", map[string]any{"title": "work"})
	callOK(t, client, "chat_list", nil)
	active := callOK(t, client, "chat_get_active", nil)
	chat := structuredMap(t, active)["chat"].(map[string]any)
	callOK(t, client, "chat_select", map[string]any{"chat_id": chat["id"]})
	callOK(t, client, "reasoning_set", map[string]any{"scope": "chat", "reasoning_effort": "high"})
	callOK(t, client, "reasoning_get", map[string]any{"scope": "chat"})
	callOK(t, client, "task_run", map[string]any{"prompt": "first"})
	callOK(t, client, "task_run", map[string]any{"prompt": "do-not-log-this-secret-prompt"})
	if strings.Contains(logs.String(), "do-not-log-this-secret-prompt") || !strings.Contains(logs.String(), "tool=task_run") {
		t.Fatalf("unsafe or missing tool log: %s", logs.String())
	}
	callOK(t, client, "chat_reset", map[string]any{})

	project, err := services.Projects.Active(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project.RepoPath, "commit.txt"), []byte("content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gitCmd(project.RepoPath, "config", "user.name", "MCP Test"); err != nil {
		t.Fatal(err)
	}
	if err := gitCmd(project.RepoPath, "config", "user.email", "mcp@example.invalid"); err != nil {
		t.Fatal(err)
	}
	callOK(t, client, "git_status", nil)
	callOK(t, client, "git_diff", map[string]any{"view": "working_tree"})
	if err := gitCmd(project.RepoPath, "add", "--", "commit.txt"); err != nil {
		t.Fatal(err)
	}
	callOK(t, client, "git_diff", map[string]any{"view": "staged"})
	commit := callOK(t, client, "git_commit", map[string]any{"message": "MCP commit"})
	if structuredMap(t, commit)["git_commit"].(map[string]any)["id"] == "" {
		t.Fatal("commit response did not include an ID")
	}
	callError(t, client, "git_commit", map[string]any{"message": "empty"}, "validation_error")

	closeSession()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	services, reopened := newServices(t, root)
	defer reopened.Close()
	server, err = transport.NewServer(services, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, closeSession = connect(t, server)
	defer closeSession()
	if structuredMap(t, callOK(t, client, "project_get_active", nil))["project"].(map[string]any)["slug"] != "mcp-project" {
		t.Fatal("active project did not survive restart")
	}
	callOK(t, client, "chat_get_active", nil)
}

func newServices(t *testing.T, root string) (transport.Services, *sqlite.DB) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	fake := agents.NewFake("fake", agents.Capabilities{PersistentThreads: true, ReasoningEffort: true, StructuredOutput: true})
	registry, err := agents.NewRegistry("fake", fake)
	if err != nil {
		t.Fatal(err)
	}
	projects := app.NewProjectService(db.Projects(), db.Settings(), git.CommandRunner{}, app.WorkspacePolicy{Root: filepath.Join(root, "projects")})
	agentService, err := app.NewAgentService(registry, db.Projects(), db.Chats(), db.Settings(), domain.ReasoningMedium)
	if err != nil {
		t.Fatal(err)
	}
	chats, err := app.NewChatService(projects, db.Chats(), db.Settings(), agentService)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := app.NewTaskService(projects, chats, agentService, db.Invocations(), 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return transport.Services{Projects: projects, Chats: chats, Agents: agentService, Tasks: tasks}, db
}

func connect(t *testing.T, server *mcp.Server) (*mcp.ClientSession, func()) {
	t.Helper()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), clientTransport, nil)
	if err != nil {
		_ = serverSession.Close()
		t.Fatal(err)
	}
	return clientSession, func() { _ = clientSession.Close(); _ = serverSession.Close() }
}

func callOK(t *testing.T, client *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || result.IsError || !structuredMap(t, result)["ok"].(bool) {
		t.Fatalf("%s result=%+v err=%v", name, result, err)
	}
	return result
}

func callError(t *testing.T, client *mcp.ClientSession, name string, args map[string]any, code string) {
	t.Helper()
	result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || !result.IsError {
		t.Fatalf("%s result=%+v err=%v", name, result, err)
	}
	errValue := structuredMap(t, result)["error"].(map[string]any)
	if errValue["code"] != code {
		t.Fatalf("%s error=%v want %s", name, errValue, code)
	}
}

func structuredMap(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	value, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structured content=%T %#v", result.StructuredContent, result.StructuredContent)
	}
	return value
}

func gitCmd(repo string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	return cmd.Run()
}
