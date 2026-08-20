# Architecture and design inventory

`codex-remote-exec` is a Go service that turns a trusted development machine
into a durable MCP endpoint for Codex-driven work on local Git repositories.
It is a single-process administrative service, not a general remote shell or
multi-tenant development platform.

## Product model and workflow

The service persists four concepts:

- A **project** is one Git repository beneath the configured projects root.
- A **chat** is one logical coding conversation in a project.
- An **invocation** is one recorded attempt to run a task in a chat.
- A **selection** is the active project/chat plus resolved Codex and reasoning
  settings for an operation.

The active project is service-wide state. Active-chat state is stored per
project, so selecting another repository cannot reuse a chat from the prior
project. SQLite preserves this state across restarts.

Typical flow:

1. Create an empty repository or clone one, then select its project.
2. Create or select a chat in that project.
3. Run a task; the service records an invocation and starts or resumes Codex.
4. Persist the response, backend thread ID, and final invocation outcome.
5. Inspect changes and commit only changes staged outside the service.

Reset preserves history: it archives the backend thread when possible, marks
the old chat abandoned, and creates a fresh selected chat. The application has
explicit resume behavior for abandoned chats, though the public MCP surface
does not expose a separate `chat_resume` tool.

Codex is the sole production agent. The generic adapter contract and fake agent
exist to isolate the Codex protocol and support deterministic tests; they are
not an extension mechanism for other production agents.

## Layered components

| Component | Location | Responsibility |
| --- | --- | --- |
| Bootstrap | `cmd/orchestrator` | Configuration, dependency construction, HTTP startup, and graceful shutdown. |
| Configuration | `internal/config` | YAML parsing, environment expansion, defaults, and secure setting validation. |
| Domain | `internal/domain` | Entities, lifecycle states, selection types, reasoning validation, and typed errors. |
| Application | `internal/app` | Workspace policy, active state, chat lifecycle, precedence, task orchestration, auditing, and locks. |
| Storage interfaces | `internal/storage` | Application-facing persistence contracts. |
| SQLite | `internal/storage/sqlite` | Embedded migrations plus project, chat, invocation, and settings repositories. |
| Agent boundary | `internal/agents` | Coding-agent contract, capability checks, registry, and deterministic fake. |
| Codex adapter | `internal/agents/codex` | Local `codex exec` process, JSONL response parsing, and session resume. |
| Git adapter | `internal/git` | Bounded, timeout-aware safe Git operations. |
| MCP transport | `internal/mcp` | Tool schemas/results and Streamable HTTP hosting. |
| Security | `internal/security` | OAuth access-token and JWKS validation. |
| Deployment assets | `deploy/` | systemd, HAProxy, and environment-file examples. |

MCP, SQLite, Git, subprocess, and OAuth mechanisms live at the boundary. The
application layer coordinates domain objects through repository interfaces and
the common agent contract. MCP handlers validate input and convert results;
they do not contain SQL, Git commands, or Codex protocol details.

## Public MCP surface

| Area | Tools | Purpose |
| --- | --- | --- |
| Projects | `project_create`, `project_list`, `project_select`, `project_get_active` | Manage contained Git workspaces and choose repository scope. |
| Chats | `chat_create`, `chat_list`, `chat_select`, `chat_reset`, `chat_get_active` | Manage the coding conversation in the active project. |
| Agent settings | `agent_list`, `agent_set`, `agent_get` | Configure Codex selection at global, project, or chat scope. |
| Reasoning | `reasoning_set`, `reasoning_get` | Set `low`, `medium`, or `high` reasoning at those scopes. |
| Coding | `task_run` | Run a coding request, reusing the backend thread when possible. |
| Git | `git_status`, `git_diff`, `git_commit` | Inspect changes and commit the pre-staged index. |

Tools return structured content with `ok`, a summary, and relevant current
state. Errors include a stable code and safe human-readable message.

## Configuration and precedence

One YAML file configures storage, projects root, loopback-only HTTP hosting,
and OAuth validation. `${NAME}` values expand from the environment; expanded
values are never logged. Codex is always the local `codex` executable from
`PATH`; it is not configured in YAML.

Codex is the sole production agent. Reasoning selected through MCP resolves
deterministically in this order:

1. Explicit task override.
2. Chat override.
3. Project override.
4. Persisted global override, if present.
5. Built-in `medium` fallback when the client has not selected a value yet.

Only `low`, `medium`, and `high` reasoning values are valid. Adapter capability
is checked before dispatch rather than silently ignoring a setting.

## Persistence

SQLite is the durable control plane. Ordered, embedded, forward-only migrations
maintain:

| Table | Contents |
| --- | --- |
| `projects` | Repository identity/path, clone source, optional defaults, availability, and timestamps. |
| `chats` | Project association, optional settings, backend thread ID, status, reset time, and timestamps. |
| `invocations` | Task text, resolved settings, response summary or safe error, lifecycle, and timing. |
| `settings` | Active project, active chat per project, and mutable global overrides. |
| `schema_migrations` | Applied migration versions and audit metadata. |

The pure-Go `modernc.org/sqlite` driver avoids a CGO requirement. SQLite uses
foreign keys, WAL journaling, a busy timeout, `synchronous=NORMAL`, and a
constrained writer pool for predictable single-process operation. Timestamps
are UTC RFC3339Nano text and IDs are opaque.

## Workspace and Git safety

Project directories use validated lowercase slugs and must be direct children
of `projects.root`. The workspace policy rejects absolute paths, `..`, malformed
slugs, aliases, symlinks, and canonical paths escaping the root. Selected paths
are revalidated before use and must be usable Git repositories.

Creation initializes a repository or clones one. The project record is written
only after the operation succeeds; newly created workspaces are rolled back on
failure where possible.

Git uses argument arrays, timeouts, bounded stdout/stderr, sanitized errors, and
disabled credential prompting. The closed operation set is:

- `git_status`, returning normalized repository state;
- `git_diff`, limited to `working_tree` or `staged`, without paths, revisions,
  or caller-provided flags; and
- `git_commit`, which commits only the existing staged index and never stages,
  bypasses hooks, or pushes.

There is no arbitrary Git command, reset/clean, checkout, pull/push,
force-push, branch deletion, or history-rewriting tool.

## Codex adapter

The production adapter launches the local executable directly:

```text
codex exec --json ...
codex exec resume --json ...
```

Each task starts one ordinary local CLI process. The canonical repository
directory is its working directory, normalized reasoning is passed as
`model_reasoning_effort`, and JSONL events provide the final response and Codex
session ID. A later turn resumes that session with `codex exec resume`.

Output and stderr are bounded, backend errors redact sensitive values, and
child processes terminate on cancellation. The service stores the returned
session ID so the next turn can resume it.

Normal tests use a fixture process. A real adapter test is opt-in and requires a
pre-authenticated CLI:

```sh
CODEX_RUN_INTEGRATION=1 go test ./internal/agents/codex -run TestIntegrationRealCodex
```

## Tasks and concurrency

A reference-counted keyed in-process mutex serializes each chat's turns while
allowing different chats to run concurrently. It is not a distributed lock:
run one service process and do not share its database/backend threads across
replicas.

Task execution validates the prompt, resolves project/chat, acquires and
reloads chat state, resolves settings and capabilities, writes a `running`
invocation, then starts or continues Codex under a deadline. On success it
atomically records the response, returned thread ID, and chat update. On
failure, timeout, or cancellation it records a safe terminal error.

Prompts, outputs, summaries, metadata, subprocess streams, and errors are
bounded. Full prompts and responses are not normally logged. If Codex succeeds
but SQLite cannot persist the result, the service reports persistence failure
and attempts to mark the invocation failed; manual recovery may be required.

## Transport and remote deployment

The service exposes Streamable HTTP at `/mcp` for remote use behind a reverse
proxy. The Go listener accepts only a configured loopback address. HAProxy
provides public TLS and is the only network-facing boundary.

OAuth protected-resource metadata plus minimal unauthenticated `GET /livez`
and `GET /readyz` endpoints are public; MCP calls require OAuth 2.1 bearer JWT
verification. The service checks rotating JWKS signatures, issuer, audience,
time claims, subject, and scopes. Login, registration, refresh, revocation, and
custom cryptography remain external responsibilities.

HAProxy manages request-size and concurrency limits. The service bounds headers
and keeps request, idle-session, and shutdown-drain timeouts. See
[deployment.md](deployment.md) for AWS, HAProxy, OAuth, backup, upgrade, and
rollback guidance.

## Security limits and verification

Controls include workspace containment, fixed Codex arguments, no raw-shell
tool, argument-array subprocesses,
timeouts, output limits, credential redaction, disabled Git credential prompts,
OAuth-protected remote access, and logs that omit tokens, headers, prompts,
responses, repository URLs, and environment values.

The service does not make untrusted code safe. Authorized users can direct
Codex to modify repositories, and code or Codex may process hostile input.
OAuth provides authentication but not RBAC or per-user project authorization.
TLS, proxy/firewall configuration, identity-provider security, Git remotes,
Codex sandboxing, token revocation, and host hardening remain operational
responsibilities.

Regular checks are:

```sh
make fmt
make test
make vet
make build
```

The suite covers configuration, migrations, persistence, workspace containment,
Git behavior, selection precedence, chat/task lifecycle and concurrency, Codex
fixtures, MCP tools, OAuth/JWKS, and HTTP boundaries. Normal tests use
temporary databases/directories and require no network or paid model call.
