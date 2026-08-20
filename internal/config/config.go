package config

import (
	"bytes"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Server struct {
		Listen            string        `yaml:"listen"`
		RequestTimeout    time.Duration `yaml:"request_timeout"`
		ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
		IdleTimeout       time.Duration `yaml:"idle_timeout"`
		SessionTimeout    time.Duration `yaml:"session_timeout"`
		ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
	} `yaml:"server"`
	Auth struct {
		Enabled   bool          `yaml:"enabled"`
		Issuer    string        `yaml:"issuer"`
		Audience  string        `yaml:"audience"`
		JWKSURL   string        `yaml:"jwks_url"`
		Scopes    []string      `yaml:"scopes"`
		ClockSkew time.Duration `yaml:"clock_skew"`
	} `yaml:"auth"`
	Storage struct {
		SQLitePath string `yaml:"sqlite_path"`
	} `yaml:"storage"`
	Projects struct {
		Root string `yaml:"root"`
	} `yaml:"projects"`
}

func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	var c Config
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	if err := expandConfigEnv(&c); err != nil {
		return Config{}, err
	}
	c.setDefaults()
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// expandConfigEnv expands only values the running service consumes. In
// particular, inactive OAuth settings must not require environment variables.
func expandConfigEnv(c *Config) error {
	values := []*string{&c.Server.Listen, &c.Storage.SQLitePath, &c.Projects.Root}
	if c.Auth.Enabled {
		values = append(values, &c.Auth.Issuer, &c.Auth.Audience, &c.Auth.JWKSURL)
		for i := range c.Auth.Scopes {
			values = append(values, &c.Auth.Scopes[i])
		}
	}
	for _, value := range values {
		expanded, err := expandEnv(*value)
		if err != nil {
			return err
		}
		*value = expanded
	}
	return nil
}

func (c *Config) setDefaults() {
	if c.Server.RequestTimeout == 0 {
		c.Server.RequestTimeout = 15 * time.Minute
	}
	if c.Server.ReadHeaderTimeout == 0 {
		c.Server.ReadHeaderTimeout = 5 * time.Second
	}
	if c.Server.IdleTimeout == 0 {
		c.Server.IdleTimeout = 2 * time.Minute
	}
	if c.Server.SessionTimeout == 0 {
		c.Server.SessionTimeout = 30 * time.Minute
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = 30 * time.Second
	}
	if c.Auth.ClockSkew == 0 {
		c.Auth.ClockSkew = 30 * time.Second
	}
}

func expandEnv(value string) (string, error) {
	var missing string
	expanded := os.Expand(value, func(key string) string {
		v, ok := os.LookupEnv(key)
		if !ok || v == "" {
			missing = key
			return ""
		}
		return v
	})
	if missing != "" {
		return "", fmt.Errorf("%w: environment variable %q is unset", domain.ErrValidation, missing)
	}
	return expanded, nil
}
func (c Config) Validate() error {
	if strings.TrimSpace(c.Server.Listen) == "" {
		return fmt.Errorf("%w: server.listen is required", domain.ErrValidation)
	}
	if err := validateHTTPServer(c); err != nil {
		return err
	}
	if err := validateLimits(c); err != nil {
		return err
	}
	if strings.TrimSpace(c.Storage.SQLitePath) == "" {
		return fmt.Errorf("%w: storage.sqlite_path is required", domain.ErrValidation)
	}
	if filepath.IsAbs(c.Projects.Root) == false {
		return fmt.Errorf("%w: projects.root must be absolute", domain.ErrValidation)
	}
	return nil
}

func validateHTTPServer(c Config) error {
	host, _, err := net.SplitHostPort(c.Server.Listen)
	if err != nil {
		return fmt.Errorf("%w: server.listen must be an IP address and port: %v", domain.ErrValidation, err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsLoopback() {
		return fmt.Errorf("%w: server.listen must use a loopback IP address", domain.ErrValidation)
	}
	// Authentication is optional for a private, loopback-only deployment. The
	// listener restriction is always enforced separately by the HTTP transport.
	if !c.Auth.Enabled {
		return nil
	}
	for name, raw := range map[string]string{"issuer": c.Auth.Issuer, "jwks_url": c.Auth.JWKSURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("%w: auth.%s must be an HTTPS URL", domain.ErrValidation, name)
		}
	}
	audience, err := url.Parse(c.Auth.Audience)
	if err != nil || audience.Scheme != "https" || audience.Host == "" || audience.User != nil || audience.RawQuery != "" || audience.Fragment != "" || audience.Path != "/mcp" {
		return fmt.Errorf("%w: auth.audience must be the canonical public HTTPS /mcp URL", domain.ErrValidation)
	}
	if len(c.Auth.Scopes) == 0 {
		return fmt.Errorf("%w: at least one auth scope is required", domain.ErrValidation)
	}
	for _, scope := range c.Auth.Scopes {
		if strings.TrimSpace(scope) == "" || strings.ContainsAny(scope, " \t\r\n") {
			return fmt.Errorf("%w: auth scopes must be non-empty tokens", domain.ErrValidation)
		}
	}
	return nil
}

func validateLimits(c Config) error {
	for name, value := range map[string]time.Duration{
		"request_timeout": c.Server.RequestTimeout, "read_header_timeout": c.Server.ReadHeaderTimeout,
		"idle_timeout": c.Server.IdleTimeout, "session_timeout": c.Server.SessionTimeout,
		"shutdown_timeout": c.Server.ShutdownTimeout,
	} {
		if value <= 0 || value > 24*time.Hour {
			return fmt.Errorf("%w: server.%s must be between 1ns and 24h", domain.ErrValidation, name)
		}
	}
	if c.Auth.ClockSkew < 0 || c.Auth.ClockSkew > 5*time.Minute {
		return fmt.Errorf("%w: auth.clock_skew must be between 0 and 5m", domain.ErrValidation)
	}
	return nil
}
