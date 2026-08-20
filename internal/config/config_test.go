package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validConfig(sqlitePath, projectsRoot string) string {
	return "server:\n  listen: 127.0.0.1:8080\nauth:\n  enabled: true\n  issuer: https://auth.example\n  audience: https://mcp.example/mcp\n  jwks_url: https://auth.example/jwks\n  scopes: [mcp]\nstorage:\n  sqlite_path: " + sqlitePath + "\nprojects:\n  root: " + projectsRoot + "\n"
}

func TestLoadExpandsEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	root := filepath.Join(dir, "projects")
	t.Setenv("ORCH_TEST_ROOT", root)
	if err := os.WriteFile(path, []byte(validConfig(filepath.Join(dir, "db.sqlite"), "${ORCH_TEST_ROOT}")), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Projects.Root != root {
		t.Fatalf("unexpected config: %+v", config)
	}
}

func TestValidateRejectsMissingRequiredConfiguration(t *testing.T) {
	var config Config
	config.Server.Listen = "127.0.0.1:1"
	config.Storage.SQLitePath = "x"
	config.Projects.Root = "/tmp/x"
	if err := config.Validate(); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestLoadRejectsUnsetEnvironmentVariable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  listen: ${NOT_SET_LISTEN}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unset environment error")
	}
}

func TestLoadLoopbackHTTPAndOAuthConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(validConfig(filepath.Join(dir, "db.sqlite"), filepath.Join(dir, "projects"))), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.RequestTimeout == 0 || config.Auth.ClockSkew == 0 {
		t.Fatalf("security defaults not applied: %+v", config.Server)
	}
}

func TestLoadPreservesIssuerFromDiscovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	configText := strings.Replace(validConfig(filepath.Join(dir, "db.sqlite"), filepath.Join(dir, "projects")), "issuer: https://auth.example", "issuer: https://auth.example/", 1)
	if err := os.WriteFile(path, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Auth.Issuer != "https://auth.example/" {
		t.Fatalf("issuer=%q", config.Auth.Issuer)
	}
}

func TestLoadAllowsUnauthenticatedLoopbackConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	configText := "server:\n  listen: 127.0.0.1:8080\nauth:\n  enabled: false\nstorage:\n  sqlite_path: " + filepath.Join(dir, "db.sqlite") + "\nprojects:\n  root: " + filepath.Join(dir, "projects") + "\n"
	if err := os.WriteFile(path, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("unauthenticated loopback config: %v", err)
	}
}

func TestLoadIgnoresOAuthPlaceholdersWhenAuthenticationDisabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	configText := "server:\n  listen: 127.0.0.1:8080\nauth:\n  enabled: false\n  issuer: ${MCP_OAUTH_ISSUER}\n  audience: ${MCP_OAUTH_AUDIENCE}\n  jwks_url: ${MCP_OAUTH_JWKS_URL}\nstorage:\n  sqlite_path: " + filepath.Join(dir, "db.sqlite") + "\nprojects:\n  root: " + filepath.Join(dir, "projects") + "\n"
	if err := os.WriteFile(path, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("disabled auth must ignore OAuth placeholders: %v", err)
	}
}

func TestLoadRejectsNonLoopbackBindingsAndInvalidAudience(t *testing.T) {
	base := "server:\n  listen: %s\nauth:\n  enabled: true\n  issuer: https://auth.example\n  audience: %s\n  jwks_url: https://auth.example/jwks\n  scopes: [mcp]\nstorage:\n  sqlite_path: /tmp/x.db\nprojects:\n  root: /tmp/projects\n"
	for name, values := range map[string][2]string{
		"wildcard":        {"0.0.0.0:8080", "https://mcp.example/mcp"},
		"private address": {"10.0.0.10:8080", "https://mcp.example/mcp"},
		"plain audience":  {"127.0.0.1:8080", "http://mcp.example/mcp"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(fmt.Sprintf(base, values[0], values[1])), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestLoadRejectsRemovedConfiguration(t *testing.T) {
	for _, removed := range []string{
		"server:\n  transport: stdio\n",
		"agents:\n  default: codex\n",
		"subprocess:\n  agent_env_allowlist: [PATH]\n",
		"defaults:\n  reasoning_effort: high\n",
	} {
		t.Run(removed, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(validConfig("/tmp/x.db", "/tmp/projects")+removed), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("expected removed setting to be rejected")
			}
		})
	}
}

func TestExampleConfigurationIsValid(t *testing.T) {
	t.Setenv("ORCHESTRATOR_WORKSPACE", t.TempDir())
	t.Setenv("MCP_OAUTH_AUDIENCE", "https://mcp.example/mcp")
	t.Setenv("MCP_OAUTH_ISSUER", "https://auth.example")
	t.Setenv("MCP_OAUTH_JWKS_URL", "https://auth.example/.well-known/jwks.json")
	if _, err := Load(filepath.Join("..", "..", "config.example.yaml")); err != nil {
		t.Fatalf("example configuration: %v", err)
	}
}
