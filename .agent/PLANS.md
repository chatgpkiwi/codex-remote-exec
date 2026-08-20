# Phase 9 implementation plan

## Objective

Make the single-process service deployable behind HAProxy for authenticated
ChatGPT MCP access. HAProxy terminates public TLS; the Go service accepts plain
HTTP only on a loopback listener, with no proxy-identity or forwarded-header
configuration.

## User-service conversion

The deployment target is a single trusted operator. Convert the installer from
a root-owned system service to a user-level systemd service, deriving the target
account from the user who invoked `sudo`. Install configuration, binary, unit,
and state below that account's home directory; enable lingering so the service
survives logout; and validate all configured writable paths as that account.

## Compatibility decisions

- Serve the official MCP Streamable HTTP transport at `/mcp`; do not expose a
  stdio server transport option.
- Implement the MCP OAuth 2.1 resource-server side and use an established
  external identity provider for authorization-code + PKCE. ChatGPT cannot
  present a custom API key, so static bearer tokens are not the remote auth
  mechanism.
- Publish RFC 9728 protected-resource metadata and return its URL in bearer
  challenges. Validate signed JWT access tokens against cached JWKS, exact
  issuer and audience, expiration/not-before, and configured scopes.
- Require `auth.audience` to be the canonical public HTTPS `/mcp` resource URL
  even though the upstream listener is HTTP. Reject every non-loopback listen
  address; HAProxy handles public exposure and TLS.
- Keep TLS and optional OpenAI-managed mTLS validation at HAProxy. The backend
  does not accept or infer client identity from arbitrary forwarded headers.
- Support a deliberately simple private mode with `auth.enabled: false`. It
  serves unauthenticated MCP only on the existing loopback listener and does
  not advertise OAuth metadata. This is appropriate when the operator owns the
  machine and HAProxy/firewall are the access boundary.

## Milestones

- [completed] Harden configuration, subprocess environments, and dependency
  choices; add deterministic validation tests.
- [completed] Implement JWT verification, OAuth discovery, proxy enforcement,
  Streamable HTTP, health checks, request bounds/backpressure, security headers,
  logging, and graceful drain.
- [completed] Add authenticated HTTP acceptance/security tests and verify restart
  behavior and cancellation.
- [completed] Add systemd/HAProxy/environment examples, AWS operations and
  backup/restore guidance, threat review, and complete verification.
- [completed] Convert deployment to a user-level systemd service and align
  configuration, installer, and operator documentation with that model.

## Dependencies

- Continue using `github.com/modelcontextprotocol/go-sdk` v1.7.0 for MCP HTTP,
  bearer middleware, and protected-resource metadata.
- Add `github.com/lestrrat-go/jwx/v3` for maintained JWT/JWK parsing,
  cryptographic verification, and JWKS refresh/cache behavior. Hand-written JWT
  or key-rotation logic is intentionally avoided.

## Security bounds

- HAProxy owns HTTP request body and concurrent-request limits. The service
  keeps header, request-duration, idle-session, and shutdown controls.
- Readiness checks SQLite without returning schema, paths, or configuration.
- Logs contain method, route class, status, duration, and a generated request
  ID; never authorization headers, tokens, prompts, responses, repository URLs,
  or environment values.
- Codex runs directly from the systemd service's `PATH`, inherits that service
  environment, and uses its local login. No agent/API-key/environment settings
  exist in YAML. Git disables terminal credential prompting.

## Verification

- `gofmt -w $(rg --files -g '*.go')` completed.
- `go test ./... -count=1` passed with the local loopback fixtures enabled.
- `go test -race ./... -count=1` passed.
- `go vet ./...` passed.
- `go build ./...` passed.
- `go test ./internal/mcp -run TestAuthenticatedProxyHTTPTransportAndDiscovery
  -count=1` passed as the authenticated Streamable HTTP smoke test.
- `git diff --check` passed and the repository secret-pattern scan found no
  deployed credential.
- The HAProxy example passed `haproxy -c` after substituting the unavailable
  example certificate bind with a local non-TLS validation bind. The systemd
  unit parsed successfully; `systemd-analyze verify` reported only the expected
  absence of the deployment-time service user/binary on this development host.

AWS, public TLS, OpenAI-managed mTLS, a real identity provider, and a real
ChatGPT mobile connection were not exercised locally.

## Residual-risk targets

- One service process and SQLite remain a deliberate constraint. In-process
  concurrency and per-chat locks do not coordinate multiple replicas.
- HAProxy/firewall correctness and identity-provider configuration are external
  deployment responsibilities and can only be validated locally by fixtures.
- OAuth establishes the end-user identity but this MVP grants one configured
  scope and does not add multi-user project isolation or complex RBAC.
