package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type HTTPOptions struct {
	Listen, ResourceURL, AuthorizationServer string
	RequireAuthentication                    bool
	Scopes                                   []string
	RequestTimeout                           time.Duration
	ReadHeaderTimeout                        time.Duration
	IdleTimeout                              time.Duration
	SessionTimeout                           time.Duration
	ShutdownTimeout                          time.Duration
	Verifier                                 mcpauth.TokenVerifier
	Ready                                    func(context.Context) error
	Logger                                   *slog.Logger
}

// NewHTTPHandler builds the HTTP boundary. Authentication can be disabled only
// for a private deployment; the listener remains loopback-only in all modes.
func NewHTTPHandler(server *mcp.Server, options HTTPOptions) (http.Handler, error) {
	if server == nil {
		return nil, fmt.Errorf("MCP server is required")
	}
	if options.RequireAuthentication && options.Verifier == nil {
		return nil, fmt.Errorf("token verifier is required when authentication is enabled")
	}
	var publicOrigin string
	if options.ResourceURL != "" {
		resourceURL, err := url.Parse(options.ResourceURL)
		if err != nil {
			return nil, fmt.Errorf("parse resource URL: %w", err)
		}
		publicOrigin = originOf(resourceURL)
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Logger: logger,
		// ChatGPT uses the sessionless MCP discovery protocol. Application state
		// is persisted by the services, so the HTTP transport does not need MCP
		// sessions and can advertise the current protocol during server/discover.
		Stateless:                    true,
		PropagateRequestCancellation: true,
		// HAProxy preserves the public Host header even though its backend is
		// loopback-only, so the SDK's localhost Host check is not applicable.
		DisableLocalhostProtection: true,
	})
	protected := http.Handler(streamable)
	if options.RequireAuthentication {
		metadataPath := "/.well-known/oauth-protected-resource"
		challengeURL := strings.TrimSuffix(options.ResourceURL, "/mcp") + metadataPath
		protected = mcpauth.RequireBearerToken(safeTokenVerifier(options.Verifier), &mcpauth.RequireBearerTokenOptions{
			ResourceMetadataURL: challengeURL, Scopes: options.Scopes,
		})(streamable)
	}
	protected = requestDeadline(options.RequestTimeout, protected)

	mux := http.NewServeMux()
	mux.Handle("/mcp", protected)
	if options.RequireAuthentication {
		metadataPath := "/.well-known/oauth-protected-resource"
		metadata := mcpauth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
			Resource: options.ResourceURL, AuthorizationServers: []string{options.AuthorizationServer},
			ScopesSupported: options.Scopes, BearerMethodsSupported: []string{"header"},
			ResourceName: "codex-remote-exec",
		})
		mux.Handle(metadataPath, metadata)
		mux.Handle(metadataPath+"/mcp", metadata)
	}
	mux.HandleFunc("/livez", healthHandler(nil))
	mux.HandleFunc("/readyz", healthHandler(options.Ready))
	return requestLog(logger, securityHeaders(publicOrigin, mux)), nil
}

func safeTokenVerifier(verifier mcpauth.TokenVerifier) mcpauth.TokenVerifier {
	return func(ctx context.Context, token string, request *http.Request) (*mcpauth.TokenInfo, error) {
		info, err := verifier(ctx, token, request)
		if err == nil {
			return info, nil
		}
		if errors.Is(err, mcpauth.ErrInvalidToken) {
			return nil, fmt.Errorf("%w: access token rejected", mcpauth.ErrInvalidToken)
		}
		if errors.Is(err, mcpauth.ErrOAuth) {
			return nil, fmt.Errorf("%w: authorization request rejected", mcpauth.ErrOAuth)
		}
		return nil, errors.New("token verification unavailable")
	}
}

func requestDeadline(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func healthHandler(check func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if check != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := check(ctx); err != nil {
				http.Error(w, "not ready", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}

func securityHeaders(publicOrigin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); publicOrigin != "" && origin != "" && origin != publicOrigin {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func originOf(u *url.URL) string { return u.Scheme + "://" + u.Host }

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func requestLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		id := requestID()
		w.Header().Set("X-Request-ID", id)
		wrapped := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(wrapped, r)
		args := []any{"request_id", id, "method", r.Method, "route", routeClass(r.URL.Path), "status", wrapped.status, "duration_ms", time.Since(started).Milliseconds()}
		if r.URL.Path == "/livez" || r.URL.Path == "/readyz" {
			logger.DebugContext(r.Context(), "HTTP health request", args...)
		} else {
			logger.InfoContext(r.Context(), "HTTP request", args...)
		}
	})
}

func requestID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(value[:])
}

func routeClass(path string) string {
	switch {
	case path == "/mcp":
		return "mcp"
	case strings.HasPrefix(path, "/.well-known/"):
		return "oauth_metadata"
	case path == "/livez":
		return "liveness"
	case path == "/readyz":
		return "readiness"
	default:
		return "unknown"
	}
}

func RunHTTP(ctx context.Context, options HTTPOptions, handler http.Handler) error {
	if !isLoopbackListenAddress(options.Listen) {
		return fmt.Errorf("listen address must use a loopback IP address")
	}
	server := &http.Server{
		Addr: options.Listen, Handler: handler, ReadHeaderTimeout: options.ReadHeaderTimeout,
		IdleTimeout: options.IdleTimeout, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", options.Listen)
	if err != nil {
		return fmt.Errorf("listen on configured loopback address: %w", err)
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("MCP server started", "transport", "streamable_http", "listen", options.Listen)
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(listener) }()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), options.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return fmt.Errorf("graceful HTTP shutdown: %w", err)
		}
		err := <-errCh
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func isLoopbackListenAddress(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	addr := net.ParseIP(host)
	return addr != nil && addr.IsLoopback()
}
