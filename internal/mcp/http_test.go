package mcp_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	transport "github.com/codex-remote-exec/codex-remote-exec/internal/mcp"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAuthenticatedLoopbackHTTPTransportAndDiscovery(t *testing.T) {
	services, db := newServices(t, t.TempDir())
	defer db.Close()
	services.AuthScopes = []string{"mcp"}
	server, err := transport.NewServer(services, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	handler, err := transport.NewHTTPHandler(server, httpOptions(func(_ context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
		if token != "valid" {
			return nil, mcpauth.ErrInvalidToken
		}
		return &mcpauth.TokenInfo{UserID: "user-1", Expiration: time.Now().Add(time.Hour), Scopes: []string{"mcp"}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	resp, err := http.Get(httpServer.URL + "/.well-known/oauth-protected-resource")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	metadata, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(metadata), `"resource":"https://mcp.example/mcp"`) || !strings.Contains(string(metadata), `"https://auth.example"`) {
		t.Fatalf("metadata status=%d body=%s", resp.StatusCode, metadata)
	}

	request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	resp, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status=%d", resp.StatusCode)
	}

	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, token: "valid"}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "http-test", Version: "1"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: httpServer.URL + "/mcp", HTTPClient: client, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if got := session.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Fatalf("protocol version = %q, want current sessionless discovery protocol", got)
	}
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 18 {
		t.Fatalf("tools=%d err=%v", len(tools.Tools), err)
	}
	if tools.Tools[0].Meta["securitySchemes"] == nil {
		t.Fatal("OAuth security scheme was not advertised")
	}
	for _, tool := range tools.Tools {
		if tool.Title == "" {
			t.Fatalf("tool %q has no title", tool.Name)
		}
		if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || tool.Annotations.OpenWorldHint == nil {
			t.Fatalf("tool %q has incomplete safety annotations: %+v", tool.Name, tool.Annotations)
		}
	}
}

func TestHTTPAuthChallenge(t *testing.T) {
	services, db := newServices(t, t.TempDir())
	defer db.Close()
	server, err := transport.NewServer(services, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	options := httpOptions(func(context.Context, string, *http.Request) (*mcpauth.TokenInfo, error) {
		return &mcpauth.TokenInfo{UserID: "user", Expiration: time.Now().Add(time.Hour), Scopes: []string{"mcp"}}, nil
	})
	handler, err := transport.NewHTTPHandler(server, options)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	request := mcpRequest(t, httpServer.URL+"/mcp", "", `{}`)
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("challenge status=%d header=%q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}

}

func TestUnauthenticatedLoopbackHTTPTransport(t *testing.T) {
	services, db := newServices(t, t.TempDir())
	defer db.Close()
	server, err := transport.NewServer(services, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	options := httpOptions(nil)
	options.RequireAuthentication = false
	options.ResourceURL = ""
	options.AuthorizationServer = ""
	handler, err := transport.NewHTTPHandler(server, options)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	request := mcpRequest(t, httpServer.URL+"/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("unauthenticated local request status=%d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("local request status=%d", resp.StatusCode)
	}
}

func TestHTTPTimeoutSecretRedactionReadinessAndGracefulShutdown(t *testing.T) {
	services, db := newServices(t, t.TempDir())
	defer db.Close()
	server, err := transport.NewServer(services, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	options := httpOptions(func(context.Context, string, *http.Request) (*mcpauth.TokenInfo, error) {
		return nil, errors.New("secret-token-value")
	})
	options.Ready = func(context.Context) error { return errors.New("database path must stay private") }
	handler, err := transport.NewHTTPHandler(server, options)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "http://backend/readyz", nil)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || strings.Contains(recorder.Body.String(), "database") {
		t.Fatalf("readiness status=%d body=%q", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	request = mcpRequest(t, "http://backend/mcp", "secret-token-value", `{}`)
	request.RemoteAddr = "127.0.0.1:1234"
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "secret-token-value") {
		t.Fatalf("auth failure status=%d body=%q", recorder.Code, recorder.Body.String())
	}

	deadlineOptions := httpOptions(func(ctx context.Context, _ string, _ *http.Request) (*mcpauth.TokenInfo, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	deadlineOptions.RequestTimeout = 20 * time.Millisecond
	deadlineHandler, err := transport.NewHTTPHandler(server, deadlineOptions)
	if err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	request = mcpRequest(t, "http://backend/mcp", "valid", `{}`)
	request.RemoteAddr = "127.0.0.1:1234"
	started := time.Now()
	deadlineHandler.ServeHTTP(recorder, request)
	if time.Since(started) > time.Second {
		t.Fatal("request deadline did not cancel verifier")
	}

	runCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := transport.RunHTTP(runCtx, options, handler); err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}
}

func TestRunHTTPRejectsNonLoopbackListener(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := transport.RunHTTP(ctx, transport.HTTPOptions{Listen: "10.0.0.10:8080"}, http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected loopback listener error, got %v", err)
	}
}

func httpOptions(verifier mcpauth.TokenVerifier) transport.HTTPOptions {
	return transport.HTTPOptions{
		Listen: "127.0.0.1:0", ResourceURL: "https://mcp.example/mcp", AuthorizationServer: "https://auth.example",
		RequireAuthentication: true, Scopes: []string{"mcp"}, RequestTimeout: time.Minute, ReadHeaderTimeout: time.Second,
		IdleTimeout: time.Minute, SessionTimeout: time.Minute, ShutdownTimeout: time.Second,
		Verifier: verifier, Logger: discardLogger(),
	}
}

func mcpRequest(t *testing.T, endpoint, token, body string) *http.Request {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

type headerTransport struct {
	base  http.RoundTripper
	token string
}

func (t headerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
