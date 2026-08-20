package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/agents/codex"
	"github.com/codex-remote-exec/codex-remote-exec/internal/app"
	"github.com/codex-remote-exec/codex-remote-exec/internal/config"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"github.com/codex-remote-exec/codex-remote-exec/internal/git"
	transport "github.com/codex-remote-exec/codex-remote-exec/internal/mcp"
	"github.com/codex-remote-exec/codex-remote-exec/internal/security"
	"github.com/codex-remote-exec/codex-remote-exec/internal/storage/sqlite"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	path := os.Getenv("ORCHESTRATOR_CONFIG")
	if path == "" {
		path = "config.yaml"
	}
	c, err := config.Load(path)
	if err != nil {
		logger.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	if err = os.MkdirAll(c.Projects.Root, 0700); err != nil {
		logger.Error("create projects root failed", "error", err)
		os.Exit(1)
	}
	localCodex, err := codex.NewLocal()
	if err != nil {
		logger.Error("local Codex initialization failed", "error", err)
		os.Exit(1)
	}
	registry, err := agents.NewRegistry("codex", localCodex)
	if err != nil {
		logger.Error("agent configuration failed", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := sqlite.Open(ctx, c.Storage.SQLitePath)
	if err != nil {
		logger.Error("storage initialization failed", "error", err)
		os.Exit(1)
	}
	runner := git.CommandRunner{Env: append(os.Environ(), "GIT_TERMINAL_PROMPT=0")}
	projectRepo, chatRepo, invocationRepo, settingsRepo := db.Projects(), db.Chats(), db.Invocations(), db.Settings()
	projects := app.NewProjectService(projectRepo, settingsRepo, runner, app.WorkspacePolicy{Root: c.Projects.Root})
	agentService, err := app.NewAgentService(registry, projectRepo, chatRepo, settingsRepo, domain.ReasoningMedium)
	if err != nil {
		logger.Error("agent service initialization failed", "error", err)
		_ = db.Close()
		os.Exit(1)
	}
	chats, err := app.NewChatService(projects, chatRepo, settingsRepo, agentService)
	if err != nil {
		logger.Error("chat service initialization failed", "error", err)
		_ = db.Close()
		os.Exit(1)
	}
	tasks, err := app.NewTaskService(projects, chats, agentService, invocationRepo, 0, 0, 0)
	if err != nil {
		logger.Error("task service initialization failed", "error", err)
		_ = db.Close()
		os.Exit(1)
	}
	services := transport.Services{Projects: projects, Chats: chats, Agents: agentService, Tasks: tasks}
	services.AuthScopes = c.Auth.Scopes
	server, err := transport.NewServer(services, logger)
	if err != nil {
		logger.Error("MCP server initialization failed", "error", err)
		_ = db.Close()
		os.Exit(1)
	}
	httpOptions := transport.HTTPOptions{
		Listen: c.Server.Listen, ResourceURL: c.Auth.Audience, AuthorizationServer: c.Auth.Issuer,
		Scopes: c.Auth.Scopes, RequestTimeout: c.Server.RequestTimeout, ReadHeaderTimeout: c.Server.ReadHeaderTimeout,
		IdleTimeout: c.Server.IdleTimeout, SessionTimeout: c.Server.SessionTimeout, ShutdownTimeout: c.Server.ShutdownTimeout,
		RequireAuthentication: c.Auth.Enabled, Ready: db.PingContext, Logger: logger,
	}
	if c.Auth.Enabled {
		verifier, verifierErr := security.NewJWTVerifier(ctx, security.OAuthConfig{
			Issuer: c.Auth.Issuer, Audience: c.Auth.Audience, JWKSURL: c.Auth.JWKSURL, ClockSkew: c.Auth.ClockSkew,
		}, nil)
		if verifierErr != nil {
			logger.Error("authentication initialization failed", "error", verifierErr)
			_ = db.Close()
			os.Exit(1)
		}
		defer verifier.Close(context.Background())
		httpOptions.Verifier = verifier.Verify
	}
	handler, handlerErr := transport.NewHTTPHandler(server, httpOptions)
	if handlerErr != nil {
		logger.Error("HTTP transport initialization failed", "error", handlerErr)
		_ = db.Close()
		os.Exit(1)
	}
	err = transport.RunHTTP(ctx, httpOptions, handler)
	if err != nil && ctx.Err() == nil {
		logger.Error("MCP server stopped", "error", err)
		_ = db.Close()
		os.Exit(1)
	}
	logger.Info("shutdown requested")
	if err := db.Close(); err != nil {
		logger.Error("storage shutdown failed", "error", err)
		os.Exit(1)
	}
}
