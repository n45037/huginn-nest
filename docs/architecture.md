# Architecture — Huginn Nest

The nest is the authoritative server for one Huginn community. One binary
serves HTTP and WebSocket, stores state in SQLite, and owns the community's
identity key. Clients can connect directly; a flock is optional discovery, never
in the message path.

## System shape

```text
client
   |
   v
reverse proxy (TLS)
   |
   v
nest binary (Fiber)
  |-- middleware: request ID, request log, recover, rate limits (later)
  |-- handlers: meta (N01), auth (N02), rooms/channels (N03), messages (N05)
  |-- gateway hub: sessions, sequence numbers, resume buffer (N04)
  |-- permissions resolver: one place, applied at HTTP and gateway (N07)
  |-- retention worker (N09)
  |-- attachment cleanup worker (N08/N09)
  |-- SFU behind an interface (N10/N11)
  |-- Lua sandbox (N12)
   |
   v
data/nest.db (SQLite, WAL, incremental auto-vacuum)
data/nest_ed25519.key
data/attachments/ (later)
```

## Packages

| Path | Responsibility |
|---|---|
| `cmd/nest` | CLI: `serve`, `version`; process lifecycle and dependency wiring |
| `internal/config` | TOML + `HUGINN_*` environment configuration, validation |
| `internal/http` | Fiber app, routes, middleware, handlers |
| `internal/logging` | `log/slog` construction |
| `internal/store` | SQLite pool, embedded migrations, store methods |
| `internal/nestkey` | Ed25519 nest identity key |
| `internal/id` | Type-prefixed ULID generation |
| `internal/version` | API, gateway, and build version metadata |
| `migrations` | Embedded forward-only SQL |
| `spec` | Pinned `huginn-protocol` snapshot |

Later chunks fill in `internal/auth`, `internal/gateway`, `internal/domain`,
`internal/permissions`, `internal/retention`, `internal/attachments`,
`internal/media`, and `internal/lua` as described in `docs/PLAN.md`.

## Boundaries

- Handlers do not contain SQL; they call store methods.
- Domain logic does not import Fiber.
- Configuration is loaded once in `cmd/nest`; packages do not read the
  environment directly.
- Permissions will be resolved in one package and applied at the HTTP and
  gateway boundaries. UI gating is never trusted.
- The gateway hub will own session state; handlers publish events through it.
- Retention and attachment cleanup are separate goroutines with explicit
  shutdown.
- The SFU stays behind an interface so it can be split into another process
  later.

## Request flow

1. Fiber assigns or propagates `X-Request-ID`, logs the request, and recovers
   panics.
2. A handler validates untrusted input and checks authentication/permissions at
   the boundary.
3. Domain logic calls store methods; SQL is parameterized.
4. If an event is required, the handler publishes it through the gateway hub.
5. The response is JSON. Internal errors are logged with the request ID and
   returned as a generic protocol error envelope.

## Data model

N01 creates:

- `nest_meta`: key/value identity rows (`nest_id`, `name`, `description`,
  `created_at`).
- `nest_stats`: one row with `message_count`, `last_eviction_at`, and
  `last_reconcile_at` for retention.
- `schema_migrations`: applied embedded migration versions.

Later migrations add users, refresh tokens, rooms, channels, messages, mentions,
attachments, reactions, invites, bans, roles, member roles, read states, audit
log, settings, and the pending attachment deletion queue.

## Storage and lifecycle

- SQLite uses `modernc.org/sqlite` (pure Go), WAL journaling, a busy timeout,
  foreign keys, and `auto_vacuum=INCREMENTAL` at first creation. The DSN applies
  these pragmas to every pooled connection.
- The data directory is created 0700; the database, WAL/SHM files, and nest key
  are 0600.
- Migrations are embedded and applied at startup before the listener accepts
  traffic. They are forward-only; rollback is restoring a backup.
- `serve` starts the store, migrations, nest identity, key, HTTP listener, and
  drains on SIGTERM for up to `shutdown_timeout`. Shutdown order will become:
  stop accepting requests, close gateway sessions, stop workers, close the
  database.
- `/healthz` is liveness; `/readyz` pings SQLite and returns 503 on failure.

## Versioning and compatibility

- The public API is `/api/v1` and is additive-only. Never remove or rename a v1
  field.
- The well-known document at `/.well-known/huginn` advertises the pinned spec
  version, API and gateway versions, feature flags, limits, software, and the
  nest public key. `/.well-known/huginn-nest.json` is a deprecated alias.
- The gateway shares the HTTP listener and negotiates its version in
  HELLO/IDENTIFY (N04).
- The vendored `spec/` snapshot is authoritative; its source tag, commit, and
  manifest hash are recorded in `SPEC_SOURCE`.
