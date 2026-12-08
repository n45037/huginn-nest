# AGENTS.md — Huginn Nest

## Mission

Build the self-hosted Huginn nest: a single-binary, Discord-like community server written in Go with Fiber v3. The nest is authoritative for its own community: identity records, rooms, channels, messages, permissions, moderation, gateway events, and the WebRTC SFU for voice/video.

## Repository boundary

This repo owns:

- HTTP API and WebSocket gateway.
- Nest identity and user authentication.
- Rooms, channels, messages, invites, roles, permissions, and moderation.
- SQLite persistence, migrations, message retention, and attachment storage.
- Pion-based WebRTC SFU and voice/video signaling.
- Lua scripting runtime and admin API (later).
- Single-binary and Docker deployment.

This repo does **not** own:

- The wire protocol. `huginn-protocol` is normative.
- The desktop client. `huginn-client` owns that.
- The public directory/search service. `huginn-flock` owns that.
- Flock registration policy. The nest only signs and submits its own listing.

## Read order (every session)

1. `AGENTS.md`
2. `docs/PLAN.md`
3. `docs/PROGRESS.md` — read the **Hand-off** section first
4. `plans/<current-chunk>.md`

Do not read every chunk file or the whole repository. Read only what the current chunk references.

## Hard rules

- Work **one chunk at a time**. A chunk has 3–5 tasks. Stop at the chunk boundary even if there is time left.
- Update the task checkboxes in the current chunk file as you complete them.
- Update `docs/PROGRESS.md` before ending every session, including a complete hand-off note.
- Do not start the next chunk.
- If the current chunk file does not exist, create it from the chunk index in `docs/PLAN.md` before writing code.
- Never invent endpoints, opcodes, fields, or event names. If the spec is missing something, stop and record the gap in `docs/PROGRESS.md`.
- API v1 is additive-only: never remove or rename a v1 field; unknown events are ignored by clients.
- Enforce every permission server-side. UI gating is not security.
- SQLite is created with WAL, `busy_timeout`, `foreign_keys=ON`, and `auto_vacuum=INCREMENTAL`. Migrations are forward-only; back up before destructive changes.
- Message retention is off by default. Eviction is asynchronous and must never block message inserts.
- Attachment files are deleted through the retry queue, never inline in the request path.
- Lua scripts are sandboxed and capability-scoped. Never run unsandboxed code.
- Nest private keys stay in the data directory with restrictive permissions; never log or commit them.
- Never commit secrets, tokens, private keys, or production data.
- Every source file must start with the AGPL-3.0-or-later header defined in **License headers**. A file without the header is not done.
- Run `make check` before claiming a task is done.
- Commit after each task with a conventional commit message.
- If `.git` does not exist, initialize it in N01 and make the initial commit.

## Session protocol

1. Read the four files in the read order.
2. Check `docs/PROGRESS.md` for the exact next task and known traps.
3. If code exists, run `make check` to establish a green baseline.
4. Work tasks in order, checking boxes and committing after each task.
5. Stop at the chunk boundary.
6. Update `docs/PROGRESS.md` with status, what works, what is broken, next task, traps, and commands.
7. Push the branch if a remote exists.

## Commands

These commands are created in N01. Until then, they are targets, not guarantees.

```bash
make dev       # run the nest locally
make test      # go test ./...
make lint      # go vet + golangci-lint
make check     # lint + test + build
make sync-spec # update the vendored protocol snapshot
```

Direct commands:

```bash
go test ./...
go test -race ./...
go vet ./...
golangci-lint run
go run ./cmd/nest
```

## License headers

Every source file must begin with the AGPL-3.0-or-later header below. It is the
notice described by `LICENSE`; the license file contains the project notice and
the terms and conditions, without the how-to-apply appendix.

```text
Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
Copyright (C) 2026 Artemii Fedotov (n45037)

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published
by the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program.  If not, see <https://www.gnu.org/licenses/>.
```

Use the file's comment syntax: `//` for Go and Rust, `--` for SQL and Lua, and
`#` for shell scripts, Makefiles, and Dockerfiles. Put a shebang first when one
exists. Leave one blank line between the header and the first package comment
or code.

Scope: Go, Rust, SQL, shell, Makefile, Dockerfile, Lua, and any future source
language. Markdown, TOML, YAML, JSON, and compose files are exempt, as are
vendored or generated files that keep an upstream header. In a Dockerfile, keep
the `# syntax=...` parser directive on the first line and place the header after
it.

Rules:

- New files are not complete until the header is present.
- Keep the first line accurate for this repository; never change the copyright line.
- Never remove, shorten, or replace the header.
- If a generated or vendored file cannot carry the header, record the exception in `docs/PROGRESS.md`.

## Definition of done

A task is done only when:

- Code is implemented and follows the architecture boundaries below.
- Tests cover the new behavior, including failure paths and permission checks.
- `make check` is green.
- Every new or modified source file carries the AGPL header from **License headers**.
- The protocol fixtures still pass.
- The chunk checkbox is checked.
- The commit is made with a conventional message.
- `docs/PROGRESS.md` is updated before the session ends.

## Architecture map (intended)

```text
nest/
  AGENTS.md
  docs/
    PLAN.md
    PROGRESS.md
    architecture.md
    security.md
    deployment.md
    adr/
  plans/
    01-foundation.md
    ...
  spec/                    # pinned snapshot of huginn-protocol
  SPEC_VERSION
  cmd/
    nest/                  # main binary
  internal/
    config/                # env + TOML config
    http/                  # Fiber routes, middleware, handlers
    auth/                  # Ed25519 challenge, JWT, refresh tokens
    gateway/               # WebSocket hub, sessions, events, resume
    domain/                # rooms, channels, messages, roles, members
    store/                 # SQLite, migrations, queries
    permissions/           # bitfield resolution and caching
    retention/             # async eviction and disk reclamation
    attachments/           # upload/download, file deletion queue
    media/                 # Pion SFU, voice/video signaling
    lua/                   # sandboxed scripting (later)
    version/               # API/feature metadata
  migrations/
  data/                    # local runtime data, never committed
  Dockerfile
  compose.yaml
```

Rules:

- Handlers do not contain SQL. Use store methods.
- Domain logic does not know about Fiber.
- Permissions are resolved in one place and applied at the handler and gateway boundary.
- The gateway hub owns session state; handlers publish events through it.
- The retention worker and attachment cleanup worker are separate goroutines with explicit shutdown.
- The SFU is embedded in the nest process for v1; keep it behind an interface so it can be split later.

## Cross-repo contracts

- `huginn-protocol` is normative. The nest vendors a pinned snapshot in `spec/` and records the version in `SPEC_VERSION`.
- Do not change wire behavior in a nest-only session. If a protocol change is required, stop and record it in `docs/PROGRESS.md`; the change starts in `huginn-protocol`, then lands in nest/flock/client.
- The nest must keep serving v1 responses for old clients even when new features are added.
- Flock registration uses the nest keypair and the signed challenge flow defined by `huginn-flock`.
- The client guide is downstream; if a nest change affects client behavior, note it in the hand-off.

## Security rules

- Treat all request bodies, headers, filenames, and WebSocket payloads as untrusted.
- Enforce authentication and permissions on every protected route and every dispatch.
- Use parameterized SQL only.
- Validate upload content type and size; never trust the filename for storage paths.
- Prevent SSRF in flock/health/attachment URL fetches.
- Rate-limit auth, message sends, uploads, invites, and gateway connections.
- Hash refresh tokens at rest; rotate on use; revoke on logout.
- Never log tokens, private keys, message contents, or IP addresses without a retention policy.
- Lua scripts get capabilities, not ambient authority.
- Run the server behind TLS in production; document the reverse-proxy setup.

## Hand-off note requirements

`docs/PROGRESS.md` must contain:

- Last session date and agent.
- Current chunk and exact next task.
- Build/test status.
- What works.
- What is broken or stubbed.
- Traps, environment quirks, and commands that matter.
- Open questions or protocol gaps.

The hand-off is written for an agent with no memory of the previous session. If it would not be enough to continue, it is not complete.

## What not to do

- Do not add a second HTTP framework.
- Do not put SQL in handlers.
- Do not trust client-side permission checks.
- Do not make retention synchronous with message sends.
- Do not delete attachment files inline in a request.
- Do not run Lua without the sandbox and capability checks.
- Do not work on multiple chunks in one session.
- Do not modify the vendored `spec/` by hand; use `make sync-spec`.
- Do not add or edit a source file without the AGPL header.
