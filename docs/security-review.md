# Phase 9 threat review

The review covered the remote boundary and the existing privileged paths.

- Project paths remain slug-derived beneath one configured root. Existing paths
  are canonicalized; absolute input, `..`, aliases, and symlink escape are
  rejected before Git or Codex receives a working directory.
- Git uses argument arrays and a fixed operation set. Clone credentials are
  redacted from normalized errors, output is bounded, terminal prompting is
  disabled, and remote callers cannot provide flags, revisions, paths,
  executables, or arbitrary commands. Commit never stages or pushes.
- The only production agent is the local `codex` executable resolved from the
  systemd service's `PATH`. Its arguments are fixed, JSONL output/stderr are
  bounded and sanitized, and no API key or agent environment is configured by
  the service.
- HTTP configuration rejects every non-loopback listener and requires
  `auth.audience` to be the canonical public HTTPS `/mcp` URL. The plain
  backend is reachable only on the local host; HAProxy owns its public TLS
  exposure and the firewall must not expose the backend port.
- OAuth bearer JWTs require a verified signature, key ID/algorithm accepted by
  the configured JWKS, exact issuer/audience, expiration, subject, timing, and
  scopes. JWKS documents and key counts are bounded. Authentication failures
  are generic and tokens are never logged. Issuer/JWKS URLs cannot contain
  credentials, query strings, or fragments.
- HAProxy manages MCP body and concurrency limits. The service bounds HTTP
  headers, request duration, idle sessions, subprocess output, and task
  prompts/responses. Same-chat calls remain serialized. Graceful shutdown
  drains up to a configured deadline.
- Request logs use generated IDs and route classes, not untrusted request IDs,
  client addresses, headers, bodies, prompts, responses, repository URLs, or
  environment values. Health and OAuth discovery disclose no internal paths or
  versions.

Residual risks are operational: a misconfigured HAProxy/firewall can expose
plain HTTP; identity-provider and JWKS compromise defeats OAuth; bearer-token
revocation is bounded by provider token/key behavior; authorized operators can
consume agent capacity; repositories and Codex may process hostile source; and
OAuth identity does not add per-user project authorization. This remains a
single trusted-operator, single-process service and must not share its SQLite
database across replicas.
