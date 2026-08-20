# Private deployment behind HAProxy

## Boundary and authentication

The public endpoint is `https://<host>/mcp`. HAProxy terminates TLS and sends
plain HTTP to a loopback-only backend. The service refuses every non-loopback
listen address; HAProxy owns public exposure, TLS termination, and request
limits.
Do not expose port 8000 in an AWS security group or host firewall.

The default configuration has `auth.enabled: false`, so a private loopback
service has no identity-provider requirement. Keep port 8000 inaccessible from
the network. HAProxy, its TLS configuration, and your host firewall are then
the access boundary; only expose its public endpoint to networks and clients
you trust.

OAuth 2.1 is available when `auth.enabled: true`. ChatGPT discovers the
resource through `/.well-known/oauth-protected-resource`, signs the user in
through an external authorization server using authorization code + PKCE, and
sends the resulting JWT as `Authorization: Bearer ...`. The service verifies
the JWT signature with rotating JWKS plus exact issuer, audience, expiration,
not-before, subject, and required scopes on every request. The configured
`auth.audience` must exactly equal the public HTTPS `/mcp` endpoint.

Choose an established identity provider which publishes OAuth/OIDC discovery,
supports PKCE S256 and either Client ID Metadata Documents (preferred), dynamic
client registration, or a predefined ChatGPT client, and preserves the MCP
`resource` parameter as the token audience. Configure the exact ChatGPT
redirect URI shown in the app management UI. This service deliberately does
not implement an authorization server, passwords, registration, token refresh,
or token revocation.

For the full provider-neutral setup, including where each OAuth value comes
from, see [OAuth setup](oauth-setup.md).

When OAuth is enabled, all tools advertise the configured scopes and `/mcp`
rejects a missing or invalid token with `401` plus an RFC 9728
`resource_metadata` challenge. `GET /livez`, `GET /readyz`, and OAuth metadata
are unauthenticated and return no paths, versions, configuration, or database
details. In private mode, `/mcp` has no application-level authentication and
OAuth metadata is not served.

For a published ChatGPT plugin, also consider validating the OpenAI-managed
client certificate at the HAProxy TLS boundary. OAuth authenticates the end
user; mTLS authenticates ChatGPT as the client. Use the current OpenAI CA/SAN
requirements and verify the complete HAProxy configuration independently.

## Install on one AWS Linux VM

1. Install Git and the tested Codex CLI for the user who will run the service;
   ensure `codex` is available in `~/.local/bin`, `/usr/local/bin`, or
   `/usr/bin`. Authenticate the CLI with that user's normal local login.
2. Configure HAProxy from `deploy/haproxy.cfg.example`, install a trusted public
   certificate, validate with `haproxy -c`, and reload it. HAProxy and this
   service must run on the same VM; the backend is always loopback-only.
3. Run `./setup.sh` as the user who should own the service. It builds and runs
   from the checkout: `.bin/` contains the binary, `.runtime/` the local
   configuration and environment file, `.db/` SQLite state, `.log/` service
   output, and `.projects/` managed repositories. These paths are ignored by
   Git. On a fresh install, setup asks whether OAuth is enabled and, when it is,
   collects the issuer, audience, and JWKS URL into those local files. Setup
   installs only a user-systemd
   symlink that points back to the rendered local unit; it does not require
   `sudo` or enable lingering. Run
   `systemctl --user start codex-remote-exec`, then inspect status and JSON
   journal logs. Stop it later with `systemctl --user stop codex-remote-exec`.
4. In the ChatGPT app/plugin management UI, enter the public `/mcp` URL. If
   OAuth is enabled, complete linking in the mobile browser and validate
   discovery, PKCE, token audience, scopes, tool listing, and one harmless
   call. In private mode, validate the proxy/firewall boundary and one harmless
   call from an allowed client.

The AWS security group should allow inbound 443 only from the intended client
population (or the current published ChatGPT connector ranges when an allowlist
is required), allow administration only through the chosen private management
path, and never allow public access to 8000. Restrict outbound traffic according
to operational needs while allowing the identity-provider JWKS endpoint,
OpenAI/Codex, Git remotes, DNS, and time synchronization. An IP allowlist is an
additional control, not authentication.

## Limits, logs, and operations

HAProxy provides request-size and concurrency controls. The service retains
header, request-lifetime, idle-session, and shutdown-drain timeouts. Per-chat
task serialization and bounded Git/Codex output remain active.

JSON application logs go to stderr/journald. They include request ID, route
class, method, status, and duration. They do not include authorization headers,
tokens, forwarded client addresses, prompts, responses, repository URLs, or
environment values. Configure journald retention (`SystemMaxUse` and
`MaxRetentionSec`) to the site's policy and ship only scrubbed logs. Do not
enable raw prompt/response logging.

Codex inherits the user service environment and uses that user's local Codex
login; this service does not configure or consume an OpenAI API key. Git
terminal credential prompts are disabled. Prefer a read-only deploy credential
for clones. Never place secrets in YAML, Git URLs, unit files, or project
repositories.

## Backup, restore, upgrade, and rollback

SQLite runs in WAL mode. For a consistent backup, use SQLite's online backup
command as the user who runs the service, for example:

```sh
sqlite3 .db/orchestrator.db ".backup '.db/orchestrator-$(date +%F).backup.db'"
```

Protect backups as sensitive mode-0600 data, encrypt them in the backup system,
retain and test them under policy, and back up project Git repositories
separately. A raw copy of only the main database while WAL writes continue is
not a valid backup.

To restore, stop the service, preserve the current database/WAL/SHM as a
rollback set, restore the verified backup to a temporary name, set ownership
and mode 0600, atomically move it into place, start the service, and confirm
`/readyz` plus persisted project/chat selection. Never restore two service
instances against one database.

For upgrades, build and test a versioned binary, back up SQLite, stop the
service, atomically switch the binary, start it, and verify readiness and an
authenticated MCP handshake. Roll back the binary and database together if a
new migration is incompatible. The current migrations are forward-only.

## Residual risks

- This is a single-user administrative coding service. OAuth identifies the
  caller but does not provide per-user project isolation or RBAC. Give the scope
  only to trusted operators.
- HAProxy TLS, optional mTLS, headers, firewall rules, identity-provider policy,
  token revocation latency, Git remotes, Codex sandboxing, and AWS hardening are
  external controls. Test them in the deployed environment.
- Limits reduce denial-of-service impact but do not provide distributed rate
  limiting. One authorized user can still consume agent capacity.
- In-process locks and SQLite support one service process. Do not run multiple
  replicas against the same state.
