# codex-remote-exec

`codex-remote-exec` is a self-hosted service for working with Codex on one or
more Git repositories from an MCP-capable client. It gives a conversational
client a durable place to keep projects, coding chats, and a small set of safe
Git actions instead of treating every request as a fresh command-line session.

## What it is for

Use it when you want a trusted coding assistant to work on repositories hosted
on a development machine while you interact with it remotely. A project maps
to one Git repository; a chat maps to one ongoing coding conversation in that
project. The service remembers those choices across restarts, so you can return
to the same work later.

The intended shape is deliberately small: one trusted operator, one service
process, SQLite-backed state, and Codex as the only production coding agent.
It is not a web IDE, a Git hosting product, a general shell gateway, or a
multi-user collaboration platform.

## How a typical session works

1. Connect an MCP client to the service.
2. Create or choose a project, which is a safely contained Git repository.
3. Start a chat or choose an existing one for that project.
4. Ask Codex to make progress on the work, then inspect the resulting changes.
5. Use the provided Git status, diff, and already-staged commit actions when
   appropriate.

Chats retain their conversation identity with Codex where supported. Starting
fresh does not erase the earlier chat or its audit record.

## Safety-minded by design

The service keeps repositories under a configured root, limits its Git surface
to status, diff, and committing changes that were explicitly staged already,
and avoids exposing arbitrary shell commands. Remote deployments are designed
for authenticated access through a private backend and HTTPS reverse proxy.

This is still a powerful administrative tool: an authorized user can direct
Codex to modify repositories on its host. Deploy it only for trusted operators
and follow the deployment guidance before exposing it remotely.

## Learn more

- [Architecture notes](docs/architecture.md) — layer boundaries and current
  constraints.
- [Deployment guide](docs/deployment.md) — running the authenticated remote
  service behind HAProxy.
- [OAuth setup guide](docs/oauth-setup.md) — connecting a private ChatGPT MCP
  endpoint to an OAuth/OIDC identity provider.
- [Configuration example](config.example.yaml) — the available service settings.

## Project status

The core service, Codex adapter, MCP tool surface, safe Git workflow, and
authenticated remote-deployment hardening are implemented. The project remains
intentionally single-process and single-trusted-operator; multi-user access,
horizontal scaling, and broad Git administration are outside its scope.

For contributors, `make fmt`, `make test`, `make vet`, and `make build` run the
standard local checks.

## Systemd installation

Run `./setup.sh` directly as the user who will own the service. It builds the
binary into `.bin/` and keeps service configuration, SQLite state, logs, and
managed project repositories in `.runtime/`, `.db/`, `.log/`, and `.projects/`
under this checkout. Those paths are ignored by Git. The only file outside the
checkout is a user-systemd symlink back to the rendered local unit; setup does
not require `sudo`, copy files into your home data directories, or enable
linger. Use `systemctl --user start codex-remote-exec` and
`systemctl --user stop codex-remote-exec` to operate it.

On the first run, setup asks whether to enable OAuth. If enabled, it prompts
for the issuer, audience, and JWKS URL and writes them to the local runtime
files. The default private mode requires no configuration. The installer uses
the Go toolchain version declared in `go.mod`.
