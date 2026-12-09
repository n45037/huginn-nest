# PLAN.md — Huginn Nest

Status: N14 integration feedback complete
Updated: 2026-12-09
Repository: `huginn-nest`

## 1. Vision

Build the self-hosted Huginn nest: a single-binary, Discord-like community server written in Go with Fiber v3. The nest is authoritative for its own community: identity records, rooms, channels, messages, permissions, moderation, gateway events, and the WebRTC SFU for voice and video.

A nest must:

- Run from one binary plus a data directory.
- Work without any central account service.
- Let an owner create rooms and many text/voice channels.
- Keep serving old clients after new features are added.
- Enforce every permission server-side.
- Let the owner cap total message history and reclaim disk asynchronously.
- Stay operable by one person with a backup and an upgrade command.

## 2. Non-goals

For v1:

- Federation between nests.
- End-to-end encrypted channels or DMs.
- Direct messages.
- A web client.
- A plugin marketplace or unsandboxed scripts.
- A separate media server process; the SFU is embedded behind an interface.
- Multi-tenant hosting of many independent communities in one process.
- App-store distribution. Releases are GitHub binaries and a Docker image.

## 3. Stack and pinned versions

| Area | Choice |
|---|---|
| Language | Go 1.26+ (local toolchain 1.27.4) |
| HTTP | Fiber v3.7 |
| Database | SQLite via `modernc.org/sqlite` (pure Go), WAL, FTS5, `auto_vacuum=INCREMENTAL` |
| Future database | PostgreSQL adapter behind the store interface |
| WebRTC | Pion v4 |
| Lua | `gopher-lua` sandbox (N12) |
| Auth | Ed25519 challenge-response, short-lived JWT access token, rotating refresh token |
| IDs | ULID with type prefixes |
| Logging | `log/slog` |
| Config | TOML + environment overrides |
| Migrations | Embedded SQL, forward-only |
| Packaging | Single binary, Docker image, compose example |

## 4. Architecture

```text
nest/
  cmd/nest/                  main binary
  internal/
    config/                  TOML + env config
    http/                    Fiber routes, middleware, handlers
    auth/                    Ed25519 challenge, JWT, refresh tokens
    gateway/                 WebSocket hub, sessions, dispatch, resume
    domain/                  rooms, channels, messages, roles, members
    store/                   SQLite, migrations, queries
    permissions/             bitfield resolution and caching
    retention/               async eviction and disk reclamation
    attachments/             upload/download, deletion queue
    media/                   Pion SFU, voice/video signaling
    lua/                     sandboxed scripting (later)
    version/                 API and feature metadata
  migrations/
  data/                      runtime data, never committed
  spec/                      pinned protocol snapshot
  SPEC_VERSION
  Dockerfile
  compose.yaml
```

Rules:

- Handlers do not contain SQL. Use store methods.
- Domain logic does not know about Fiber.
- Permissions are resolved in one place and applied at the HTTP and gateway boundary.
- The gateway hub owns session state; handlers publish events through it.
- The retention worker and attachment cleanup worker are separate goroutines with explicit shutdown.
- The SFU is embedded in v1 but sits behind an interface so it can be split later.
- The app wires dependencies in `cmd/nest`; packages do not reach into each other's internals.

### Runtime model

- Fiber serves HTTP and WebSocket on one listener.
- A gateway hub tracks sessions, sequence numbers, and a bounded resume buffer.
- A retention worker wakes on a signal or interval, deletes batches, and reclaims disk.
- An attachment cleanup worker drains `pending_file_deletions` with retries and backoff.
- The SFU owns peer connections per voice channel.
- Shutdown order: stop accepting requests, close gateway sessions, stop workers, close the database.

### Request flow

```text
HTTP request -> middleware (request ID, auth, rate limit) -> handler
             -> permission check -> domain service -> store -> SQLite
             -> gateway publish (if an event is required) -> response
```

## 5. Data model

- `nest_meta` — key/value: nest ID, name, created_at, schema version.
- `users` — id, public_key, username, display_name, avatar_key, created_at, banned_until, is_owner.
- `refresh_tokens` — id, user_id, token_hash, expires_at, revoked_at, rotated_from.
- `rooms` — id, name, position, created_at.
- `channels` — id, room_id, type (`text`, `voice`, `video`), name, topic, position, nsfw, slowmode_seconds, created_at.
- `messages` — id (ULID), channel_id, author_id, content, embeds (JSON), created_at, edited_at, reply_to (soft reference; missing parent renders as deleted), nonce.
- `message_mentions` — message_id, user_id.
- `attachments` — id, message_id, filename, content_type, size, storage_key (ON DELETE CASCADE).
- `reactions` — message_id, user_id, emoji.
- `invites` — code, created_by, expires_at, max_uses, uses.
- `bans` — user_id, reason, expires_at.
- `roles` — id, name, color, permissions, position, hoist.
- `member_roles` — user_id, role_id.
- `read_states` — user_id, channel_id, last_read_message_id, last_read_at.
- `audit_log` — id, actor_id, action, target, metadata, created_at.
- `nest_settings` — key/value, including retention config.
- `nest_stats` — message_count, last_eviction_at, last_reconcile_at.
- `pending_file_deletions` — id, storage_key, attempts, next_attempt_at, created_at.
- `lua_scripts` — later, with capability manifest and enabled flag.

Rules:

- Deleting a message cascades to mentions, reactions, and attachments; replies keep the soft `reply_to` reference and render as "original message deleted".
- Read states store `last_read_at` as a fallback, so evicting the cursor message does not mark the channel unread again.
- FTS5 triggers remove the search row automatically.
- Attachments are per-message in v1. If attachment reuse is added later, deletion needs reference counting.

## 6. Protocol and compatibility

- `huginn-protocol` is normative. The nest vendors a pinned snapshot in `spec/` and records `SPEC_VERSION` plus the source and manifest hash in `SPEC_SOURCE`.
- `/.well-known/huginn` advertises:
  - `spec_version` and the `nest` summary (`id`, `name`, description, icon, public URL).
  - `api.versions`/`api.base_url` and `gateway.versions`/`gateway.url`.
  - open `features` flags and `limits` (`message_length`, `attachment_mb`).
  - `software` and `public_key` for flock registration.
- `/.well-known/huginn-nest.json` remains a deprecated alias of the same document.
- API v1 is additive-only. Never remove or rename a v1 field.
- Unknown fields and unknown gateway events are ignored by clients.
- Deprecations get at least two minor releases and twelve months.
- Contract tests run the vendored fixtures against the live API and gateway.
- The nest must keep serving older clients with roughly the same responses after upgrades.

## 7. Message retention

Retention is a global, owner-controlled cap on total messages in the nest. It is off by default.

Runtime configuration in `nest_settings` (not TOML):

| Key | Default |
|---|---|
| `enabled` | `false` |
| `max_messages` | `100000` |
| `batch_size` | `1000` |
| `check_interval_ms` | `30000` |

Semantics:

- Owner-only `GET /api/v1/nest/retention` and `PATCH /api/v1/nest/retention`.
- Enabling retention triggers an immediate reconciliation and drain.
- Oldest messages first, ordered by `(created_at, id)`.
- Soft limit: the count may exceed the limit by one batch while the worker catches up.
- Insert/delete updates `nest_stats.message_count` in the same transaction.
- A successful insert that crosses the limit sends a non-blocking signal to the worker.
- The worker deletes in batches with hysteresis, then runs `incremental_vacuum` and periodically truncates the WAL.
- Each batch is capped at `min(batch_size, count - max_messages)`, so the final drain does not overshoot below the cap.
- Attachment files are queued in `pending_file_deletions`; the cleanup worker retries with backoff. Manual deletes use the same queue.
- Eviction emits one `messages.pruned` gateway event per affected channel per batch: `{channel_id, before_message_id, deleted_count}`. A null `before_message_id` means clear the channel cache. The planning label `MESSAGES_PRUNED` is not a wire value.
- Metrics: message count, evicted count, retention lag, last run time. Warn when inserts outpace eviction.
- `auto_vacuum=INCREMENTAL` must be set when the database is first created. Enabling it later requires a one-time `VACUUM`.
- `VACUUM` is an explicit admin action, never part of the request path.

A future `max_total_bytes` uses the same eviction path. Attachments dominate disk usage, so byte-based retention is a likely v1.1 feature.

## 8. Lua scripting

Implemented in N12 behind the opt-in `[lua]` configuration. The pinned v1
contract has no Lua admin or command-discovery surface, so lifecycle is an
operator CLI and commands are dispatched from ordinary message text.

- Runtime: `gopher-lua` in a disposable child process with an empty environment.
- Skip `os`, `io`, `package`, `debug`, `coroutine`, and `channel`; allow `base`, `table`, `string`, and `math`. gopher-lua v1.1.2 has no UTF-8 library.
- Capability manifest per script: `messages.send`, `messages.read`, `members.read`, `voice.read`, `storage`.
- Event hooks: `on_message`, `on_member_join`, `on_member_leave` (reserved), `on_voice_state`, `on_command`.
- `huginn` module: `send_message`, `reply`, `register_command`, `get_member`, `storage_get`, `storage_set`, `log`.
- Resource limits: wall clock, memory, host calls, logs, source size, fan-out, and a per-script storage quota. Instruction accounting is a recorded gap.
- Operator CLI for add/list/enable/disable/logs/remove and capability review. There is no HTTP admin API in the pinned contract.

## 9. Voice and video

Voice (N10):

- Voice state model, join/leave, permissions.
- Pion v4 SFU per voice channel; RTP forwarding.
- ICE server config, public IP/UDP port, TURN documentation.
- Gateway voice signaling and speaking events.
- Load test with headless peers.

Video (N11):

- Video track publish/subscribe and simulcast with VP8/VP9.
- Screen share as a separate m-line; v1 has no per-track source metadata.
- Server-side layer selection from REMB with hysteresis and keyframe requests;
  v1 has no client subscription message or layer preference.
- `STREAM` permission, live enforcement, and `voice.state` flag clearing.

## 10. Security model

- Treat every request body, header, filename, and WebSocket payload as untrusted.
- Enforce authentication and permissions on every protected route and dispatch.
- Parameterized SQL only.
- Validate upload content type and size; never trust the filename for storage paths.
- Prevent SSRF in flock/health/attachment URL fetches.
- Rate-limit auth, message sends, uploads, invites, and gateway connections.
- Hash refresh tokens at rest; rotate on use; revoke on logout.
- Nest private keys live in the data directory with restrictive permissions; never log or commit them.
- Never log tokens, private keys, message contents, or IP addresses without a retention policy.
- Lua scripts get capabilities, not ambient authority.
- Run behind TLS in production; document the reverse-proxy setup.

## 11. Milestones

| Milestone | Outcome |
|---|---|
| M0 Foundations | N01: Fiber app, SQLite, well-known, health, Docker, CI |
| M1 Text MVP | N02–N05: auth, rooms/channels, gateway, messages |
| M2 Community | N06–N09: invites/members, roles/moderation, attachments/reactions, retention |
| M3 Voice | N10: voice signaling and SFU |
| M4 Video | N11: video and screen share |
| M5 Lua | N12: sandboxed scripting |
| M6 Release | N13: hardening, backup, metrics, release |

## 12. Chunk index

| Chunk | Status | File |
|---|---|---|
| N01 Foundation and meta | complete | `plans/01-foundation.md` |
| N02 Identity and auth | complete | `plans/02-identity-auth.md` |
| N03 Rooms and channels | complete | `plans/03-rooms-channels.md` |
| N04 Gateway | complete | `plans/04-gateway.md` |
| N05 Text messaging | complete | `plans/05-text-messaging.md` |
| N06 Invites and members | complete | `plans/06-invites-members.md` |
| N07 Roles, permissions, moderation | complete (kick/ban/timeout blocked) | `plans/07-roles-permissions.md` |
| N08 Attachments and reactions | complete | `plans/08-attachments-reactions.md` |
| N09 Message retention and disk management | complete | `plans/09-retention.md` |
| N10 Voice signaling and SFU | complete | `plans/10-voice.md` |
| N11 Video and screen share | complete | `plans/11-video.md` |
| N12 Lua runtime | complete | `plans/12-lua.md` |
| N13 Hardening and release | complete | `plans/13-hardening-release.md` |
| N14 Integration feedback | complete | `plans/14-integration-feedback.md` |

Each chunk has 3–5 tasks and must fit in one session. See `AGENTS.md` for the stop rule.

## 13. Cross-repo contracts

- `huginn-protocol` — normative OpenAPI, AsyncAPI, JSON Schema, and fixtures.
- `huginn-client` — reference client; consumes the nest API and gateway.
- `huginn-flock` — discovery; receives signed nest listings and health checks.
- This repo — server implementation and nest-side compatibility.

Rules:

- Protocol changes start in `huginn-protocol`, then land here, then in the client and flock.
- Do not change wire behavior in a nest-only session.
- The nest must keep serving v1 responses for old clients.
- Flock registration uses the nest keypair and the signed challenge flow defined by the protocol.
- If a change affects client behavior, note it in the hand-off.

## 14. Risks

| Risk | Mitigation |
|---|---|
| SQLite write contention | WAL, busy timeout, single writer, read pool if needed, Postgres adapter path |
| Retention deletes data users expected to keep | Off by default, owner-only config, explicit warning, backups documented, soft limit with metrics |
| SQLite does not shrink after deletes | `auto_vacuum=INCREMENTAL` at creation, periodic `incremental_vacuum`, WAL checkpoint truncate |
| WebRTC NAT and device complexity | Voice after text MVP, Pion, TURN docs, real-network test plan |
| Lua sandbox escapes | Capability model, instruction/memory/time limits, security tests |
| Protocol drift | Vendored spec, fixtures, contract tests, compatibility matrix |
| Permission bugs | One resolver, server-side checks, permission matrix tests |
| Migration failures | Forward-only migrations, backup before destructive changes, integrity check in N13 |
| Abuse and DoS | Rate limits, request size limits, auth backoff, upload quotas |
| Single-binary scope creep | 3–5 task chunks, hard stop rule, milestone gates |

## 15. Decisions and ADRs

Create ADRs in `docs/adr/` for:

- SQLite with `modernc.org/sqlite` and the Postgres adapter boundary.
- Auth and refresh-token model.
- Gateway session and resume buffer design.
- Retention semantics and disk reclamation.
- Embedded SFU and the split path.
- Lua sandbox and capability model.
- Backup and upgrade strategy.

## 16. Current state

- N01 foundation is complete: Fiber app, SQLite with migrations, meta endpoints, nest identity key, Docker, CI, and docs.
- N02 identity and auth is complete: the `1.0.0-rc.1` snapshot is vendored, the normative meta responses are served, and challenge/registration/verify/refresh/logout, bearer authentication, rate limits, and auth audit work.
- N03 rooms and channels is complete: first-user ownership, the permission stub, room/channel CRUD, ordering, cursor pagination, default bootstrap, and HTTP tests.
- N04 gateway is complete: `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeats, live revocation, sequenced dispatch, resume replay, presence, backpressure, and graceful shutdown.
- N05 text messaging is complete: message schema, nonce idempotency, slowmode, embeds, mentions, before/after/around pagination, edits/deletes, and message gateway events.
- N06 invites and members is complete: hashed invite codes with expiry/uses/revocation, invite-only registration, the member list/get/nickname API, and `member.add`/`member.update` gateway events.
- N07 roles and permissions is complete: the `@everyone` role, role CRUD, hierarchy, effective permission resolution, channel overwrites, channel visibility, gateway audience filtering, and operator role assignment. Kick/ban/timeout and `member.remove` are blocked by missing contract endpoints and are recorded gaps.
- N08 attachments and reactions is complete: 25 MiB multipart uploads, authenticated downloads, message attachment IDs, reaction add/remove with counts, `reaction.*` events, and the async file-deletion/prune worker.
- N09 message retention and disk management is complete: transactional message counting, owner-only runtime settings API, asynchronous oldest-first eviction with per-channel `messages.pruned` events, attachment-queue integration, and incremental-vacuum/WAL reclamation.
- N10 voice signaling and SFU is complete: in-memory voice sessions, the pinned REST surface, an embedded Pion v4 Opus SFU, gateway `VOICE_SIGNAL`, `voice.state`/`voice.speaking`, ICE/TURN configuration, and headless multi-peer tests.
- N11 video and screen share is complete: VP8/VP9 codec policy, camera and
  screen-share forwarding, simulcast grouping by m-line, per-subscriber layer
  selection from REMB with hysteresis, PLI keyframe translation, and live
  `STREAM` enforcement. v1 has no client subscription or per-track source
  metadata, so selection is server-side and both sources are forwarded without
  a wire label.
- N12 Lua runtime is complete: opt-in, capability-scoped scripts run in
  disposable child processes with wall-clock and memory limits; the `huginn`
  module exposes messages, member lookup, commands, storage, and logs; hooks
  cover messages, commands, member joins, voice state, and a reserved leave
  hook; operator CLI lifecycle and `features.lua` are wired. There is no wire
  admin surface because the pinned contract defines none.
- N13 hardening and release is complete: private Prometheus/pprof admin
  listener, public security headers and JSON body limits, verified
  backup/restore with migration and SQLite integrity commands, GoReleaser
  binaries/checksums, a tag-triggered release workflow with multi-arch GHCR
  images, and the operations/upgrade/compatibility documentation.
- N14 integration feedback is complete: signed flock registration with CLI and
  the private `/flock` page, owner-editable nest metadata, user profile
  update/lookup, the typing trigger, and room/channel gateway events.
- Git repository is initialized; N01–N14 are committed on `main`.
- `spec/` is the verified `huginn-protocol` `1.0.0-rc.2` snapshot; `SPEC_SOURCE` records its tag, commit, and manifest hash.
- `plans/01-foundation.md` through `plans/14-integration-feedback.md` are complete.
- Next: tag and publish the nest release, then run cross-repo compatibility
  tests in `huginn-client` and `huginn-flock`. Any new wire feature starts in
  `huginn-protocol`, not here.
