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
  |-- middleware: request ID/spec version, request log, recover, auth rate limits
  |-- handlers: meta (N01), auth (N02), rooms/channels (N03), messages (N05),
  |   members/invites (N06), roles/permissions (N07), attachments/reactions (N08),
  |   retention settings (N09), voice and video (N10/N11)
  |-- auth service: Ed25519 challenge, user registration, JWT/refresh tokens
  |-- gateway hub: sessions, sequence numbers, resume buffer (N04)
  |-- permissions resolver: roles, hierarchy, overwrites (N07)
  |-- attachment storage + cleanup worker (N08)
  |-- retention worker (N09)
  |-- attachment cleanup worker (N08/N09)
  |-- media service: in-memory voice sessions, permissions reconcile worker,
  |   and an embedded Pion v4 SFU for Opus, VP8, and VP9 (N10/N11)
  |-- Lua sandbox (N12)
   |
   v
data/nest.db (SQLite, WAL, incremental auto-vacuum)
data/nest_ed25519.key
data/auth_ed25519.key
data/attachments/ (opaque attachment files)
```

## Packages

| Path | Responsibility |
|---|---|
| `cmd/nest` | CLI: `serve`, `invite`, `member`, `lua`, `flock`, `backup`, `restore`, `db`, `version`; process lifecycle and dependency wiring |
| `internal/config` | TOML + `HUGINN_*` environment configuration, validation |
| `internal/http` | Fiber app, routes, middleware, handlers |
| `internal/auth` | Ed25519 challenge, registration, invite gate, tokens, REST bearer auth, rate limits |
| `internal/domain` | Fiber-free rooms, channels, messages, members, and roles |
| `internal/gateway` | WebSocket hub, sessions, heartbeat, sequences, resume, presence, member/role/reaction events, channel audiences |
| `internal/invite` | Invite code generation and SHA-256 hashing |
| `internal/attachments` | Opaque attachment storage, upload validation, and the file-deletion worker |
| `internal/retention` | Retention settings validation and the asynchronous eviction/disk-reclamation worker |
| `internal/media` | Voice sessions, REST/event wire shapes, the embedded Pion v4 SFU, and `VOICE_SIGNAL` handling |
| `internal/lua` | Sandboxed script execution, capability checks, hooks, storage, logs, and command registry |
| `internal/metrics` | Prometheus registry, HTTP observations, and nest/gateway/Lua/voice collectors |
| `internal/flock` | Flock well-known discovery, signed challenge actions, and listing status |
| `internal/admin` | Private metrics/pprof Fiber listener with optional bearer auth and the `/flock` operator page |
| `internal/backup` | Verified database/key/attachment archives and traversal-safe restore |
| `internal/permissions` | v1 permission bits, effective resolver, hierarchy, and overwrite rules |
| `internal/logging` | `log/slog` construction |
| `internal/protocol` | Wire-format helpers from the pinned snapshot |
| `internal/store` | SQLite pool, embedded migrations, store methods |
| `internal/nestkey` | Ed25519 key loading/creation for the nest and auth signer |
| `internal/id` | Type-prefixed ULID generation |
| `internal/version` | Spec, API, gateway, and build version metadata |
| `migrations` | Embedded forward-only SQL |
| `spec` | Pinned `huginn-protocol` snapshot |

`internal/media` owns the voice roster and the SFU. `internal/lua` owns script
execution and never imports Fiber; the host adapter in `cmd/nest` performs
script messages as the script owner and resolves the owner's permissions.
`internal/domain` and `internal/permissions` grow with moderation.

## Boundaries

- Handlers do not contain SQL; they call store methods.
- Domain logic does not import Fiber.
- Configuration is loaded once in `cmd/nest`; packages do not read the
  environment directly.
- Permissions are resolved in `internal/permissions` and applied at the HTTP and
  gateway boundaries. The resolver starts with the default role, ORs assigned
  roles, applies `ADMINISTRATOR`, then channel overwrites; the owner bypasses
  everything. UI gating is never trusted.
- Room/channel/member/role handlers are Fiber-free in `internal/domain`; the HTTP
  layer only binds, authorizes, and renders protocol JSON.
- The gateway hub owns session state, per-user sequences, resume buffers, and
  channel-audience filtering; REST handlers publish committed mutations through
  it.
- Attachment files are stored under opaque keys; metadata changes and file
  deletion queue rows share a transaction. A separate cleanup worker drains the
  queue and prunes unattached uploads.
- Retention and attachment cleanup are separate goroutines with explicit
  shutdown. Eviction only deletes rows and queues file keys; reclamation runs
  `incremental_vacuum` and a WAL checkpoint in the worker.
- Voice and video sessions are in memory and bound to the refresh-token family of
  the gateway connection. The media service publishes `voice.state` and
  `voice.speaking` through the gateway hub; media never imports Fiber.
- One PeerConnection exists per participant per voice channel. The SFU forwards
  Opus audio and one selected VP8/VP9 simulcast layer per subscriber, plus
  separate camera and screen-share sources, without transcoding. It stays behind
  the `internal/media` package boundary so it can be split into another process
  later.
- The media reconciler is a separate goroutine with explicit shutdown. It
  re-resolves permissions and channel existence because the nest has no
  permission-change hook.
- The admin listener is a separate Fiber app with no routes on the public
  listener. It binds to loopback by default; a non-loopback bind requires a
  bearer token. Metrics are scraped on demand from live component snapshots.
  The flock page signs with the in-process nest key; the browser never receives
  private key material.
- Backup archives use a SQLite `VACUUM INTO` snapshot plus the private keys and
  attachment files, with SHA-256 entries in a manifest. Restore verifies the
  manifest, rejects traversal/symlinks/duplicates, extracts into a sibling
  temporary directory, and renames it into place.
- Lua hooks run in short-lived child processes with an empty environment. The
  runtime queues committed events without blocking the request path, re-checks
  capabilities and channel visibility in the parent, and reloads its script set
  when the `lua.revision` settings counter changes. Script messages are
  authored by the script owner and use the same permission resolver and gateway
  publication path as REST messages.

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

N02 adds:

- `users`: account ID, unique public key, lowercase unique username, display
  name, optional avatar URL, timestamps, `banned_until`, and the single-owner
  `is_owner` flag.
- `auth_challenges`: single-use challenges bound to a public key and nest.
- `auth_token_families` and `refresh_tokens`: rotation chains with SHA-256 token
  hashes and revocation state.
- `auth_audit`: credential-free authentication event rows.

N03 adds:

- `rooms`: ID, name, position (0–1000), and timestamps.
- `channels`: ID, room ID, type (`text`, `voice`, `video`), name, optional topic,
  position, NSFW flag, slowmode seconds, and timestamps.
- `nest_meta.community_bootstrapped`: one-time marker for the default `Welcome`
  room and its `general` text and `General` voice channels.

N05 adds:

- `messages`: ULID ID, channel/author, content, embeds JSON, soft reply,
  author-scoped nonce, mention flag, timestamps, unique `(author_id, nonce)`.
- `message_mentions`: message/user pairs with cascade on message delete.

N06 adds:

- `invites`: ULID ID, SHA-256 code hash, nullable creator, timestamps, optional
  expiry, `max_uses` (`0` = unlimited), `uses`, and nullable revocation.
- `users.nickname` and `users.timeout_until` for the per-nest `Member` view.

N07 adds:

- `roles`: name, optional color, decimal permissions, position, hoist,
  mentionable, default flag, and timestamps. The default `@everyone` role is
  seeded once.
- `member_roles`: user/role assignments with cascade on either side.
- `channel_role_overwrites` and `channel_member_overwrites`: per-channel
  allow/deny bitfields with cascade. No wire surface yet.
- `audit_log`: actor, action, target, metadata JSON, and timestamp. No wire
  surface yet.

N08 adds:

- `attachments`: ID, nullable message ID, channel, uploader, filename, content
  type, size, opaque storage key, width/height, and timestamp. Cascades on
  message, channel, or user deletion.
- `reactions`: message/user/emoji primary key with cascade.
- `pending_file_deletions`: storage key, attempts, next attempt time, and
  timestamp for the retry worker.

N09 adds:

- `nest_settings`: key/value table seeded with `retention.enabled`,
  `retention.max_messages`, `retention.batch_size`, and
  `retention.check_interval_ms`.
- `nest_stats.message_count` triggers on message insert and delete, so the
  counter includes cascading channel deletes. The migration backfills the count.
- Retention status reuses `nest_stats.last_eviction_at` and
  `last_reconcile_at`; the HTTP field for the latter is `last_reconciled_at`.

N10 and N11 add no tables. Voice/video sessions and their PeerConnections are in
memory: a restart ends every session, which the protocol permits. The roster,
ICE policy, video codec policy, selected simulcast layers, and channel capacity
are rebuilt from the in-memory service on each request.

Later migrations add bans, read states, the general audit read surface, and
settings beyond retention.

## Storage and lifecycle

- SQLite uses `modernc.org/sqlite` (pure Go), WAL journaling, a busy timeout,
  foreign keys, and `auto_vacuum=INCREMENTAL` at first creation. The DSN applies
  these pragmas to every pooled connection.
- The data directory is created 0700; the database, WAL/SHM files, nest identity
  key, and auth signing key are 0600.
- Migrations are embedded and applied at startup before the listener accepts
  traffic. They are forward-only; rollback is restoring a backup.
- `serve` starts the store, migrations, nest identity, keys, auth service,
  community defaults, member service, role service, permission resolver,
  attachment storage, cleanup worker, retention worker, gateway hub, optional
  Lua runtime, optional admin listener, and HTTP listener. Shutdown order is:
  stop accepting requests, close gateway sessions with `4011`, stop the cleanup,
  retention, media, and Lua workers, close the admin listener, then close the
  database.
- The retention worker reconciles the count at startup, drains when enabled, and
  wakes on an interval or a non-blocking insert signal. Its settings are read
  from `nest_settings` on every pass.
- The SQLite DSN uses `_txlock=immediate` so read-then-write transactions such as
  eviction cannot fail on a deferred-to-immediate lock upgrade.
- `/healthz` is liveness; `/readyz` pings SQLite and returns 503 on failure.

## Versioning and compatibility

- The public API is `/api/v1` and is additive-only. Never remove or rename a v1
  field.
- The well-known document at `/.well-known/huginn` advertises the pinned spec
  version, API and gateway versions, feature flags, limits, software, and the
  nest public key. `/.well-known/huginn-nest.json` is a deprecated alias.
- The gateway shares the HTTP listener at `/gateway/v1` and negotiates its
  version in HELLO/IDENTIFY. See `docs/gateway.md`.
- The vendored `spec/` snapshot is authoritative; its source tag, commit, and
  manifest hash are recorded in `SPEC_SOURCE`.
