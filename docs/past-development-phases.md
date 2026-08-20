# Past Development Phases

This document is a sequence of implementation prompts that have already been implemented by Codex.
This does not include ALL prompts, but a few major milestones to serve as background information.
It is not guaranteed that the project still reflects the work done by these initial prompts,
because the project evolves over time.

## Phase 1 — Go foundation, configuration, and SQLite persistence

```text
Read AGENTS.md and PHASES.md completely, then inspect the repository. Implement
Phase 1 only: establish the production-quality Go foundation and the complete
initial SQLite persistence layer for codex-remote-exec.

The result must be a small runnable service foundation, not a collection of
unused placeholders. Make reasonable implementation decisions from the current
repository, and document important dependency choices before or alongside their
use.

Required work:

1. Initialize the Go module and a minimal package layout consistent with
   AGENTS.md. Add cmd/orchestrator as the executable entry point.
2. Implement one human-editable YAML or TOML configuration file format. It must
   cover private-by-default server settings, SQLite path, projects root, agent
   definitions/default agent, and the default reasoning effort. Support explicit
   environment-variable expansion for configuration values and fail clearly on
   missing/invalid required values. Never log expanded secrets.
3. Use log/slog for structured logging. Implement context-aware startup and
   graceful shutdown. Create required data directories with restrictive,
   sensible permissions. The executable must start, initialize storage, and
   remain alive until cancellation without claiming that unimplemented MCP
   service functionality exists.
4. Select a maintained SQLite driver appropriate for a Linux service. Prefer a
   pure-Go driver unless CGO has a demonstrated benefit. Configure SQLite for
   safe concurrent service use (including foreign keys, busy handling, and a
   deliberate journal mode), and explain the dependency and settings in project
   documentation.
5. Build an explicit, ordered, transactional migration system. Do not depend on
   a process working directory or use ad-hoc CREATE TABLE calls at startup. Add
   the initial projects, chats, invocations, and settings schema described in
   AGENTS.md, with foreign keys, uniqueness, lifecycle fields, useful indexes,
   and schema-version tracking. Store timestamps in a documented consistent
   format.
6. Define domain types, normalized reasoning-effort validation (low, medium,
   high), lifecycle/status values, and typed/sentinel errors without importing
   SQLite or transport concerns into the domain package.
7. Define repository interfaces at the application/domain boundary and
   implement their SQLite repositories. Cover project creation/get/list/update,
   chat creation/get/list/update and backend thread ID persistence, invocation
   creation/finish/fail, and only the service settings operations actually
   needed by the schema. Avoid speculative generic repository abstractions.
8. Add deterministic tests for configuration parsing/validation, reasoning
   validation, migrations from an empty database, migration idempotence,
   constraints, project persistence, chat persistence/thread IDs, invocation
   lifecycle, and persistence after closing/reopening the database. Tests must
   use temporary directories and require neither network access nor paid agent
   calls.
9. Add an example configuration, .gitignore entries for local databases/config
   secrets/build artifacts, and a useful README covering build, configuration,
   run, and test commands. Never commit a real secret or runtime database.
10. Add a Makefile or similarly simple documented commands for format, test,
    vet, and build. Keep generated/binary artifacts out of Git.

Dependency rule: use the Go standard library where practical. External
dependencies are justified for configuration parsing and SQLite. Record why each
production dependency is present. Do not build an MCP or JSON-RPC implementation
in this phase. When MCP is added later, it must use a maintained Go MCP SDK,
preferably the official Model Context Protocol Go SDK, rather than a custom
protocol stack.

Security and quality constraints:

- Bind privately by default in configuration.
- Do not use shell interpolation.
- Do not add Codex, Git command execution, HTTP exposure, authentication,
  or placeholder MCP handlers yet.
- Keep SQL inside the persistence layer.
- Keep the repository buildable at every commit.

Before finishing, run gofmt, the complete Go test suite, go vet, and a build of
all packages. Inspect git diff and git status. Update README and any relevant
planning notes to reflect reality. Report the architecture and dependency
decisions, files materially changed, exact verification commands and results,
and any remaining limitations. Do not claim success for checks you did not run.
```

## Phase 2 — Secure project workspaces and foundational Git operations

```text
Read AGENTS.md and PHASES.md completely, then inspect the current repository and
the completed Phase 1 implementation. Implement Phase 2 only: secure project
workspace management with Git initialization/cloning and read-only Git status.

Build the smallest end-to-end application-layer slice; do not expose MCP tools
yet.

Required work:

1. Implement a project service that creates, lists, selects, and returns the
   active project. Active-project state must survive a process restart in SQLite
   and must have unambiguous semantics if a project is unavailable.
2. Project creation must support initializing a new Git repository and cloning
   an explicitly provided Git URL. Validate names/slugs and prevent ambiguous
   selection. Persist a project only when the filesystem/Git operation reaches a
   consistent state; handle cleanup/rollback failures explicitly.
3. Implement a centralized project-root containment policy. Defend against ..,
   absolute-path injection, symlink traversal, path aliases, malformed slugs,
   and attempts to select a non-repository. Resolve paths safely beneath the
   configured projects root. Do not allow arbitrary local repo_path input to
   bypass the policy.
4. Add a Git runner built with exec.CommandContext-style argument arrays. It must
   have timeouts, bounded stdout/stderr capture, normalized typed errors, and no
   shell strings. Do not leak credentials embedded in repository URLs into logs
   or errors.
5. Implement Git init, clone, and porcelain status. Convert output into a stable
   application result rather than leaking raw command behavior throughout the
   codebase. This phase must not add reset, clean, checkout, pull, push, or other
   destructive/remote-mutating operations.
6. Make concurrent project creation/selection safe. Define transaction and
   filesystem-operation boundaries deliberately; do not hold a SQLite
   transaction open while a potentially slow clone runs.
7. Add unit and integration tests for valid creation, duplicate identity,
   selection persistence, initialized repositories, local-path clone fixtures,
   Git status, timeout/output-limit handling where practical, and path/symlink
   escape attempts. Tests must not access the network.
8. Update the example configuration and README with workspace behavior, Git
   prerequisites, security invariants, and current commands.

Before finishing, run gofmt, all Go tests, go vet, and a full build. Inspect the
diff and working tree for accidental databases, cloned fixtures, secrets, or
binaries. Report what changed, exact checks and results, and known limitations.
Do not start chat orchestration, agent adapters, MCP handlers, or write-oriented
Git tools in this phase.
```

## Phase 3 — Agent abstraction, registry, selection, and deterministic fake

```text
Read AGENTS.md and PHASES.md completely, then inspect the implementation from
Phases 1–2. Implement Phase 3 only: the Codex-isolating coding-agent contract,
agent registry, selection policy, and a deterministic fake adapter.

Required work:

1. Define a compact CodingAgent interface and request/response types supporting
   start, continue, reset, and capability discovery. Preserve backend-specific
   thread IDs/metadata without putting Codex-specific fields in public domain or
   application contracts.
2. Model capabilities explicitly, including persistent threads, reasoning
   effort, structured output, and streaming. Define clear unsupported-capability
   errors. Do not pretend a backend honored an option it cannot support.
3. Build a configuration-driven registry/factory. Validate unique enabled agent
   definitions and unknown/disabled agents at startup or at the most useful
   boundary. Do not execute arbitrary agent names supplied by callers.
4. Implement and exhaustively test agent precedence: explicit task override,
   chat override, project default, then configured global default. Implement and
   test reasoning precedence: explicit task override, chat setting, project
   setting, then configured global default.
5. Add the application operations needed to list agents and get/set the selected
   agent and reasoning setting at appropriate project/chat scopes. State changes
   must be persisted and returned explicitly. Extend migrations safely rather
   than rewriting an already-released migration if schema changes are needed.
6. Implement a deterministic, configurable in-process fake agent for tests. It
   must support stable thread IDs, start/continue/reset behavior, recorded calls,
   selectable capabilities, and injected failures without network or subprocess
   use.
7. Add focused tests for registry behavior, selection/precedence matrices,
   invalid reasoning values, disabled/unknown agents, capability mismatches, and
   fake adapter lifecycle. Include restart-persistence tests for mutable state.
8. Document the Codex integration boundary and deterministic test fake without
   presenting either as support for additional coding-agent backends.

Keep transport, CLI parsing, and concrete Codex process details out of the
orchestration/domain layers. Do not add MCP handlers in this phase.

Before finishing, run formatting, all tests, go vet, and a full build; inspect
the diff. Report material changes, verification results, and limitations.
```

## Phase 4 — Chat lifecycle, task orchestration, and invocation safety

```text
Read AGENTS.md and PHASES.md completely, then inspect the completed earlier
phases. Implement Phase 4 only: Codex-oriented chat lifecycle and task execution
through the fake agent, including durable invocation records and per-chat
serialization.

Required work:

1. Implement application services to create, list, select, get, resume, and
   reset chats within the active project. A chat must never cross project
   boundaries. Active-chat state must survive restarts and be scoped
   unambiguously to its project.
2. Define precise lifecycle transitions. Reset must preserve the old chat/audit
   history and create a clean logical conversation state; do not delete history.
   Selecting an inactive/abandoned chat must produce a clear error unless the
   documented resume operation permits it.
3. Implement task execution using the agent registry and the precedence rules
   from Phase 3. Start a backend thread when needed, continue it when a durable
   backend thread ID exists and capabilities allow it, and atomically persist
   newly returned backend identity before it can be lost.
4. Record every attempted invocation with project, chat, resolved agent,
   resolved reasoning effort, timing, status, bounded response summary, and a
   sanitized error. Ensure failures and cancellations reach terminal invocation
   states. Do not log full prompts/responses by default.
5. Serialize task turns per chat so two concurrent calls cannot corrupt thread
   state. Allow independent chats to progress concurrently. Make lock lifecycle
   safe and test it; explain the single-process limitation.
6. Add context cancellation, configurable invocation timeout, input/output size
   limits, and typed error mapping for validation, capability, timeout, backend,
   and persistence failures. Define what happens if backend success is followed
   by a persistence failure and make that risk observable.
7. Return structured application results containing the relevant project/chat,
   invocation, agent, reasoning effort, response, and backend metadata needed by
   later transports without exposing secrets.
8. Add integration tests using the fake adapter for new/continued threads,
   restart persistence, reset semantics, project isolation, precedence,
   capability failures, timeout/cancellation, injected backend failures,
   invocation lifecycle, same-chat serialization, and different-chat
   concurrency.
9. Update README/architecture documentation with state transitions, precedence,
   concurrency behavior, audit behavior, and current limitations.

Do not implement Codex subprocesses or MCP handlers yet. Before finishing,
run gofmt, all tests (including the race detector if feasible), go vet, and a
full build. Inspect the diff and report exact results and unresolved risks.
```

## Phase 5 — Codex backend through supported MCP-server mode

```text
Read AGENTS.md and PHASES.md completely, inspect the completed Phases 1–4, and
implement Phase 5 only: a production-usable Codex adapter behind the existing
CodingAgent contract.

Codex behavior and APIs can change. First inspect the installed Codex CLI and
consult current official OpenAI Codex documentation when necessary. Record the
actual supported protocol/version you implement. Use `codex mcp-server` or its
current officially supported equivalent. Do not parse human-oriented interactive
terminal output and do not invent a private approximation of the Codex protocol.

Required work:

1. Add a supervised Codex process/client boundary using argument arrays, context
   cancellation, startup/turn timeouts, bounded messages, and safe stderr
   handling. Define whether a process is per service, project, chat, or request,
   and justify the lifecycle based on the supported protocol.
2. Perform the required MCP initialization/capability negotiation with Codex.
   Prefer a maintained, official Go MCP SDK when it supports the client side;
   otherwise isolate the smallest standards-compliant client dependency in the
   Codex infrastructure package and document why. Never create a general custom
   JSON-RPC/MCP stack in orchestration code.
3. Map start, continue, reset, and capabilities to the common adapter contract.
   Store and reuse the real backend thread/conversation identifier. Set the
   selected project's canonical repository path as the working directory.
4. Translate normalized low/medium/high reasoning settings only through
   currently supported Codex options. If a value cannot be honored, return a
   capability/configuration error; document any explicit mapping.
5. Normalize backend responses and errors. Redact tokens, credentials, and
   sensitive environment values. Cap captured output and prevent a malformed or
   noisy backend from exhausting memory or hanging shutdown.
6. Register the adapter from configuration without adding Codex-specific logic
   to chat/task orchestration. Validate executable availability and configuration
   with useful errors.
7. Add protocol/unit tests with a deterministic fake subprocess or fixture
   server for initialization, start, continuation, reasoning mapping, cwd,
   cancellation, timeout, malformed messages, oversized output, process exit,
   and redaction.
8. Add a real Codex integration test gated by executable availability and any
   required authentication/environment flag. It must skip cleanly during normal
   offline tests and must never make a paid call merely because `go test ./...`
   was run.
9. Document setup, verified Codex CLI/protocol assumptions, configuration,
   integration-test opt-in, lifecycle, and limitations.

Do not expose public MCP tools or implement another coding agent in this phase. Run gofmt, normal
offline tests, go vet, and a full build. Run the opt-in integration test only if
the environment is explicitly prepared, and distinguish skipped from passed.
Inspect the diff and report verification and risks accurately.
```

## Phase 6 — Public MCP server and complete conversational tool surface

```text
Read AGENTS.md and PHASES.md completely, then inspect the completed application
and adapter layers. Implement Phase 6 only: expose the MVP application behavior
as a stable MCP server using a maintained Go MCP SDK.

Do not implement MCP framing, JSON-RPC dispatch, protocol negotiation, or schema
generation from scratch. Evaluate the current maintained Go options and use the
official Model Context Protocol Go SDK if suitable. Pin the dependency, document
why it was chosen and its version, and keep SDK types inside the transport layer.

Required work:

1. Wire a real MCP server into cmd/orchestrator with graceful startup/shutdown
   and explicit supported transport configuration. Start with the safest
   deployment-appropriate transport (stdio and/or private network transport as
   supported by the SDK); do not publicly expose an unauthenticated listener.
2. Implement the stable MVP tools from AGENTS.md:
   project_create, project_list, project_select, project_get_active,
   chat_create, chat_list, chat_select, chat_reset, chat_get_active,
   agent_list, agent_set, agent_get, reasoning_set, reasoning_get,
   task_run, and git_status.
3. Define strict input schemas and useful SDK tool descriptions so a
   conversational client can choose tools without slash commands. Reject unknown
   fields where appropriate, validate lengths/enums centrally, and never accept
   arbitrary filesystem paths, commands, or executables.
4. Return concise human-readable content plus consistent structured results.
   Every mutation must return enough current project/chat/agent/reasoning state
   for the caller to know what changed. Define stable machine-readable error
   codes mapped from the application's typed errors; do not require prose
   parsing and do not leak backend internals or secrets.
5. Keep handlers thin: argument conversion, validation, application call,
   result/error conversion. No SQL, Git subprocess, agent selection, or chat
   lifecycle logic may be implemented in handlers.
6. Add end-to-end transport tests using the MCP SDK client and fake agent. Cover
   tool discovery/schema, a complete project -> chat -> task -> continuation
   flow, selection and reasoning changes, reset, persistence after service
   restart where practical, Git status, all important validation errors, and
   concurrent same-chat task calls.
7. Add golden/contract tests for public structured response and error shapes to
   catch accidental API drift.
8. Update README with client configuration examples, transport assumptions, the
   full tool reference, response/error examples, and a local fake-agent smoke
   test. Clearly distinguish fake and Codex configuration.

Do not add arbitrary shell execution, later-phase Git mutation tools, another coding agent, or
public unauthenticated deployment. Before finishing, run gofmt, all offline
tests, go vet, and a full build; perform a local MCP smoke test. Inspect the diff
and report exact results and limitations.
```

## Phase 7 — Git diff/commit tools and MVP reliability closure

```text
Read AGENTS.md and PHASES.md completely, inspect Phases 1–6, and implement Phase
7 only: finish the safe MVP Git surface and close end-to-end reliability gaps.

Required work:

1. Implement application-layer Git diff and commit operations and expose
   git_diff and git_commit MCP tools through the existing thin transport layer.
   Reuse the secure Git runner and project containment policy.
2. git_diff must support clearly bounded, validated views (for example working
   tree versus staged) and return truncation metadata when output limits apply.
   It must not permit callers to smuggle arbitrary Git flags, revisions, path
   escapes, or commands.
3. git_commit must require an explicit non-empty message, operate only in the
   active project's repository, and have documented staging semantics. Prefer a
   design that exposes status/changed summaries before commit. Reject an empty
   commit by default. Never include ignored/untracked secrets implicitly, never
   bypass hooks unless explicitly designed and justified, and never push.
4. Return structured commit identity and before/after summaries. Normalize Git
   failures without dumping credentials or uncontrolled command output.
5. Audit all MVP tools for timeouts, size limits, cancellation, typed errors,
   logging fields, and state returned after mutation. Add structured request
   logging for tool name, project/chat/invocation IDs, selected agent, reasoning,
   duration, and outcome without logging prompts/responses by default.
6. Add local-repository integration tests for unstaged/staged diff, untracked
   behavior, successful commit, empty commit, hook failure, unusual filenames,
   bounded output, project isolation, and MCP response contracts. Configure test
   author identity locally inside fixtures; never depend on global Git config or
   network access.
7. Add a full fake-agent MCP acceptance test that exercises every MVP tool and
   reopens SQLite to prove required state survives restart.
8. Reconcile README, configuration example, architecture/tool documentation,
   and AGENTS.md completion criteria with implemented reality. Provide a short
   manual MVP smoke-test procedure.

Do not add reset --hard, clean, force push, branch deletion, checkout, pull,
push, or arbitrary Git passthrough. Run formatting, all tests (and race tests if
feasible), vet, build, and the documented smoke test. Inspect the diff and report
results, skipped checks, and remaining MVP limitations. At this phase's end the
MVP described in AGENTS.md should work end to end with the fake and configured
Codex adapters.
```

## Phase 8 — Retired (Codex-only project)

```text
Do not implement this phase. Qwen Coder and every other production coding-agent
backend are out of scope. Codex is the only supported coding agent; the fake
adapter remains solely for deterministic tests. Do not begin Phase 9 unless it
is explicitly requested in a separate task.
```

## Phase 9 — Authenticated remote deployment and operational hardening

```text
Read AGENTS.md and PHASES.md completely and inspect the completed local MVP.
Implement Phase 9 only: make the service safely deployable on a single AWS Linux
VM for authenticated remote MCP access. Keep the scope to one service process;
do not introduce Kubernetes, distributed queues, multi-region design, billing,
or complex RBAC.

Before choosing an authentication or remote MCP transport, verify the current
MCP specification and the selected Go SDK's supported production transports.
Use established TLS and authentication mechanisms/libraries; do not invent
cryptography or a custom protocol.

Required work:

1. Add a replaceable authentication middleware boundary for remote requests.
   Implement one clearly documented MVP authentication mechanism compatible with
   the chosen transport and common MCP clients. Store secrets outside Git,
   compare credentials safely, reject missing/invalid credentials consistently,
   and avoid credential logging.
2. Require encrypted transport for non-loopback access. Support TLS directly
   when appropriate or document/enforce a trusted reverse-proxy/private-network
   boundary. Refuse unsafe public binding configurations by default; any explicit
   development escape hatch must be loud and documented.
3. Add request/body/message size limits, per-request and agent timeouts,
   concurrency limits/backpressure, bounded subprocess output, security headers
   where applicable, graceful drain/shutdown, and safe SQLite backup/restore
   guidance. Preserve per-chat serialization.
4. Harden configuration validation and secret expansion/redaction. Define
   controlled environment inheritance for Git and agent subprocesses. Audit logs
   for prompt, token, repository URL, and environment leakage.
5. Add liveness and readiness behavior appropriate to the selected transport
   without exposing sensitive internal state. Add useful metrics only if they
   materially aid operation and do not expand scope significantly.
6. Provide a non-root systemd unit, example environment/config files containing
   placeholders only, filesystem permission guidance, log rotation/retention
   guidance, and an AWS deployment guide covering firewall/security-group
   posture, TLS/private connectivity, service install/upgrade/rollback, database
   backup, and client configuration.
7. Add automated tests for authentication success/failure, unsafe bind refusal,
   TLS/proxy policy, size/concurrency/rate limits as implemented, cancellation,
   graceful shutdown, secret redaction, and restart persistence. Keep tests
   local and deterministic.
8. Perform a final threat-focused review of path containment, symlinks, Git URL
   credentials, command construction, agent executable allowlisting, logs,
   transport exposure, and denial-of-service bounds. Fix in-scope findings and
   document residual risks.

Run gofmt, all offline tests, race tests where feasible, go vet, a full build,
and local authenticated transport smoke tests. Validate service/config artifacts
without requiring real cloud mutation. Inspect the final diff and report exact
results, deployment assumptions, and residual risks. Do not claim that AWS was
tested unless it actually was.
```

## Completion discipline for every phase

Each phase prompt deliberately asks Codex to inspect existing code and adapt the
slice to it. If an earlier phase left a defect that blocks the current phase,
repair the smallest necessary defect, add a regression test, and disclose the
scope change. Do not silently redesign stable public contracts.

At the end of every phase, the repository should be formatted, tested, buildable,
documented to match its actual behavior, and ready to commit as one reviewable
increment. External-agent tests must always be explicit opt-ins and skip cleanly
when their executable, authentication, or network access is unavailable.
