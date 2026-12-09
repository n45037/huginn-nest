# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N09 message retention and disk management)

## Hand-off

- **Last session:** 2026-12-09 — completed N09 end to end.
- **Current chunk:** N09 — Message retention and disk management. **Status:
  complete.** Do not start N10 until a new session is instructed.
- **Next chunk:** N10 — Voice signaling and SFU. `plans/10-voice.md` is not
  materialized yet; materialize it from the master plan before coding. Read the
  voice sections of the pinned spec first. Do not change wire behavior without a
  protocol change.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0
  issues, `go test ./...`, build). `go test -race ./...` is green. `make
  spec-check` passes against `1.0.0-rc.1` (99 golden, 94 invalid, 93 schemas,
  manifest verified). `git diff --check` is clean. The Docker image builds and a
  container starts healthy with migration `0008_retention`, startup
  reconciliation, and `401` on unauthenticated retention access. N09 has not
  been pushed or run through CI yet.
- **What works:**
  - All N01–N08 behavior remains.
  - Migration `0008_retention`:
    - Creates `nest_settings` and seeds `retention.enabled=false`,
      `retention.max_messages=100000`, `retention.batch_size=1000`, and
      `retention.check_interval_ms=30000`.
    - Backfills `nest_stats.message_count` from `COUNT(*)`.
    - Adds `messages_count_insert`/`messages_count_delete` triggers, so the
      counter is maintained even while retention is disabled and cascading
      channel deletes cannot drift it.
  - `internal/store/retention.go`:
    - Settings read and one-transaction update; status projection with
      `last_eviction_at` and `last_reconcile_at`.
    - `ReconcileMessageCount`, `MessageCount`, and `OldestMessageAt`.
    - `PruneOldestMessages`: oldest-first `(created_at, id)`, at most one batch,
      captures attachment storage keys, enqueues them in
      `pending_file_deletions`, deletes/cascades, updates `last_eviction_at`, and
      returns per-channel surviving boundaries and counts.
    - `ReclaimDisk`: `PRAGMA incremental_vacuum` plus
      `PRAGMA wal_checkpoint(TRUNCATE)`.
    - SQLite DSN sets `_txlock=immediate`, avoiding deferred-to-immediate lock
      upgrade failures in prune's read-then-write transaction.
  - `internal/retention`:
    - `Settings`, `DefaultSettings`, partial `Update.Apply`, `Validate`, and
      `FieldError` for `400 invalid_request` details.
    - Bounds: `max_messages` 100–1e9, `batch_size` 1–10000,
      `check_interval_ms` 1000–3600000, `batch_size <= max_messages`, and
      `minProperties: 1`.
    - `Worker.Status`, `Worker.Update`, `Worker.Notify`, `Worker.Run`,
      `ReconcileOnce`, and `DrainOnce`.
    - Startup reconciliation; immediate drain when enabled; coalesced,
      non-blocking wake signal; hysteresis batches until count <= limit; each
      batch capped at `min(batch_size, excess)` so it never overshoots the cap;
      disabled mode is a no-op; stop on context cancellation.
    - One `messages.pruned` per affected channel per batch through the gateway
      channel audience; a null boundary clears the channel cache.
    - Logs deleted count, resulting count, lag, max, and pass time; warns when
      inserts outpace eviction.
    - Reclaims disk only after a pass that deleted rows.
  - HTTP:
    - Owner-only `GET` and `PATCH /api/v1/nest/retention`; non-owners receive
      `403 forbidden`, unauthenticated requests `401`.
    - `GET` returns the pinned `RetentionStatus` shape: settings,
      `message_count`, `last_evicted_at`, `last_reconciled_at`.
    - `PATCH` validates the merged update atomically and returns the updated
      status. Invalid fields return `400 invalid_request` with
      `details.{field,reason}` and are not persisted.
    - Enabling signals reconciliation and a drain without restart.
    - A committed new message calls the non-blocking notifier; nonce replays do
      not.
  - Runtime: the worker is constructed with the gateway hub in `cmd/nest`,
    started alongside the attachment cleanup worker, and both are awaited after
    the listener stops.
  - Tests:
    - Store: defaults/update, trigger maintenance, prune order/boundaries/
      cascades/file queue, invalid limits, concurrent writers/count consistency,
      reclaim, missing stats row.
    - Retention: validation/merge, persistence, disabled mode, hysteresis,
      events, null boundaries, publish failure, prune failure, no-progress,
      reconcile-on-enable, wake signal, startup reconcile, interval fallback.
    - HTTP: defaults, owner/non-owner, partial/invalid updates, status shape,
      count after insert/delete, notifier only on new sends, auth requirement.
  - Docs: new `docs/retention.md`; updated messages/gateway/architecture/
    security/deployment/README/PLAN and this hand-off.
  - Real-binary smoke: fresh nest, 103 messages, defaults returned, enable with
    `max_messages=100`/`batch_size=1`, immediate async drain to 100, three
    `messages.pruned` events with correct boundaries, oldest three absent and
    survivors present, disabled mode kept 105 messages, re-enable drained to
    100, attachment file queued and removed by the cleanup worker, restart
    preserved settings and reconciled, and a post-restart insert was evicted back
    to the cap.
- **What is stubbed/broken:**
  - The cap is a soft message-count limit, not a byte limit. A burst can exceed
    it by at most one batch.
  - Concurrent owner `PATCH` requests use read-merge-write; SQLite serializes
    the writes, but two overlapping updates can lose one field update. There is
    no ETag/version precondition.
  - `PATCH` returns status after persistence but before the asynchronous drain
    completes, so the immediate response may still show a count above the new
    limit. Clients should poll or refetch.
  - Read states and FTS/search do not exist yet. There is nothing to preserve for
    an evicted read cursor and no search rows to clean; both remain recorded
    gaps for their future chunks.
  - Metrics are not implemented. The spec's recommended metric names are only
    logged fields today.
  - There is no per-channel quota, pin exemption, dry-run preview, or explicit
    admin `VACUUM` command.
  - SQLite incremental vacuum reuses free pages; the database file may not
    shrink. Backups and disk monitoring remain operator responsibilities.
  - Cleanup and retention intervals are process-local/hardcoded defaults or
    stored settings; there is no scheduler configuration beyond
    `check_interval_ms`.
  - Deletion retries remain unbounded with no dead-letter state.
  - Earlier gaps remain: kick/ban/timeout and `member.remove` are blocked by
    missing protocol endpoints; CLI role assignment does not emit
    `member.update`; `PATCH /users/@me` and `GET /users/{user_id}` are absent;
    no thumbnails, standalone reaction list, read states, typing trigger, or
    persisted gateway sequences.
- **Next task:** materialize `plans/10-voice.md` from the master plan, then start
  N10 task 1. N10 owns voice state, permissions, Pion SFU, signaling, ICE
  configuration, and voice gateway events. Do not start N10 in this session.
- **Traps:**
  - Migration order is `0001_init` … `0008_retention`. Never edit an applied
    migration; add a new one.
  - The message-count triggers are unconditional. Do not gate them on retention
    being enabled and do not remove them; status must be accurate before the
    first enable and channel cascade deletes must stay consistent.
  - `nest_stats.last_eviction_at` maps to API `last_evicted_at`;
    `nest_stats.last_reconcile_at` maps to API `last_reconciled_at`. The column
    names are intentionally unchanged.
  - `_txlock=immediate` is required in the SQLite DSN. Without it, the prune
    read-then-write transaction can fail on a snapshot upgrade under concurrent
    writers.
  - `PruneOldestMessages` accepts 1–10000. The worker passes
    `min(validated batch_size, count - max_messages)`, so the final batch is
    clamped to the excess and never deletes below the cap.
  - Attachment keys are captured before the delete and enqueued in the same
    transaction. Never unlink files in the retention path; the separate cleanup
    worker handles retries.
  - `ReclaimDisk` runs only after a pass with `deleted > 0`. `incremental_vacuum`
    does not shrink the database to zero free pages by itself.
  - The worker reconciles at startup even while disabled. Drain is the only part
    that no-ops when disabled; do not emit events while disabled.
  - `Worker.Update` reads current settings, merges, validates, and persists all
    fields in one store transaction. Invalid updates must not call the store.
  - Enabling retention signals reconcile only on the disabled→enabled
    transition; a normal enabled update signals a drain.
  - `Worker.Notify` drops the signal when disabled. It must never block the
    message create path.
  - `nextInterval` reads settings on every pass and falls back to 30s if the
    stored interval is invalid or the store fails.
  - Prune groups preserve first-seen channel order and compute the oldest
    surviving message after deletion; a channel with no survivors must emit a
    null boundary.
  - Publish failures are logged but do not stop eviction. Do not return them from
    `DrainOnce`.
  - The HTTP retention routes are registered only when `Options.Retention` is
    non-nil. Test envs use a `retentionSpy` wrapping a real worker but do not run
    it.
  - Owner checks use `currentPrincipal(c).User.IsOwner`, not a permission bit.
  - `message_handlers.go` calls `retention.Notify()` only for a new message,
    before publishing `message.create`.
  - Shutdown waits for `retentionDone` after the listener returns. Do not close
    SQLite before the worker exits.
  - The temporary N09 smoke program was under `smoketmp/` and has been removed;
    do not commit ad-hoc smoke programs.
  - `make spec-check` requires the sibling `../protocol` repository or
    `PROTOCOL_REPO`/`PROTOCOL_SNAPSHOT`. The pinned snapshot is `1.0.0-rc.1`.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `docker build -t huginn-nest:n09 .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`
  - `curl -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/nest/retention`
  - `curl -X PATCH -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"enabled":true,"max_messages":100000}' localhost:8080/api/v1/nest/retention`
  - `git log --oneline` to inspect N01–N09 commits.
- **Open questions / protocol gaps:**
  - Retention is defined but read states and FTS5 are not. A future read-state
    implementation must keep `last_read_at` usable after eviction; a future
    search implementation must clean message rows from delete triggers.
  - The protocol recommends retention metrics but does not define a metrics
    endpoint. N13 should add Prometheus/OpenTelemetry output.
  - The protocol does not say whether `PATCH` must wait for the triggered drain.
    The nest treats it as asynchronous; clients must observe status.
  - Concurrent settings updates and optimistic concurrency are unspecified.
  - Byte-based retention (`max_total_bytes`) is a likely v1.1 feature; it should
    reuse the eviction path, but attachments dominate disk usage.
  - Whether pinned messages should count toward the cap is deferred until pins
    exist.
  - Deletion retry policy and dead-letter handling remain open.
  - Earlier gaps: kick/ban/timeout, `member.remove`, role assignment over HTTP,
    user profile update/lookup, read states/unread, typing triggers, role
    mentions, thumbnails, standalone reaction list, persisted gateway
    sequences, trusted-proxy config, and audit retention.
  - N10 voice and N11 video must not invent opcodes; the pinned spec is
    authoritative.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; N08 pushed to `origin/main`; N09 committed locally, pending push |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init` … `0008_retention` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit, open/invite/closed registration |
| Owner + permissions | first user owner; default `@everyone` role; resolver, hierarchy, overwrites |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap, hidden-channel filtering |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence, message/member/role/reaction/prune dispatches, channel audience filtering |
| Messages | CRUD, nonce idempotency, slowmode, embeds, mentions, attachments, reactions, before/after/around |
| Invites | hashed codes, expiry, uses, revocation, CLI operator commands, invite-only registration |
| Members | list/get/nickname update, role hydration, join-time ordering, gateway add/update |
| Roles | default role, CRUD, hierarchy, pagination, gateway create/update/delete, operator assignment |
| Attachments | 25 MiB uploads, opaque storage, authenticated download, message attachment IDs, cleanup worker |
| Reactions | add/remove, counts/me, exact emoji keys, `reaction.*` events |
| Retention | owner-only settings API, transactional count, async oldest-first eviction, `messages.pruned`, queue/reclaim |
| Audit | internal `audit_log`; no HTTP surface |
| Moderation | kick/ban/timeout surface blocked by protocol; `banned_until` enforced in auth |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check); N09 image built and started |
| CI | workflow present; N08 run `48258836682` passed; N09 not pushed yet |
| Completed chunks | N01–N09 |
| Next chunk file | `plans/10-voice.md` not materialized |

## Session log

### 2026-12-09 — N09 message retention and disk management
- Materialized `plans/09-retention.md` and marked N09 in progress in `docs/PLAN.md`.
- Added migration `0008_retention`: settings defaults, count backfill, and
  unconditional insert/delete count triggers.
- Added `internal/store/retention.go`: settings/status, reconciliation, oldest-first
  prune with attachment queueing and per-channel boundaries, and incremental
  vacuum/WAL checkpoint reclamation. Added `_txlock=immediate` to the DSN.
- Added `internal/retention`: settings validation/merge, `FieldError`, and the
  asynchronous worker with coalesced wakeups, hysteresis, events, logging, and
  disabled-mode no-op.
- Added owner-only GET/PATCH retention handlers, the create-message notifier, HTTP
  options, and `cmd/nest` worker startup/shutdown.
- Added store, retention, and HTTP tests covering validation, triggers, prune
  order/cascades/queues, events, disabled mode, wake signals, owner checks,
  count changes, and notifier behavior.
- Added `docs/retention.md`; updated messages/gateway/architecture/security/
  deployment/README/PLAN and this hand-off.
- Verified `make check`, `go test -race ./...`, `make spec-check`,
  `git diff --check`, a Docker build/start, and a real-binary smoke test covering
  drain, events, disabled mode, attachment cleanup, restart persistence, and
  post-restart eviction.
- Commits: `8a71310` retention schema/store, `768dc98` settings/worker,
  `26889d8` HTTP/runtime wiring, `2f7f18f` batch-clamp fix, plus this
  docs/hand-off commit.

### 2026-12-09 — N08 attachments and reactions
- Added migration `0007_attachments_reactions` with attachments, reactions, and the pending file-deletion queue.
- Added `internal/attachments` opaque storage, upload validation (filename/type/size/dimensions), and the retry/prune cleanup worker.
- Added multipart upload and authenticated streaming download, body-limit changes, and the upload rate limit.
- Added message `attachment_ids`, transactional linking, nonce-replay equality, hydration, and delete/channel-delete file queueing.
- Added reaction add/remove, exact emoji validation, message reaction summaries with `me`, and `reaction.add`/`reaction.remove` channel events.
- Added storage/service/worker/store/domain/HTTP tests and `docs/attachments.md`; updated messages/gateway/security/architecture/deployment/README/PLAN.
- Commits: `d864602` attachments schema/storage, `6eb2dc4` upload/download, `655541d` message attachments, `b12add7` reactions, `3fae7d1` docs/hand-off, plus this CI note. CI run `48258836682` passed.

### 2026-12-08 — N07 roles and permissions
- Added migration `0006_roles_permissions` with roles, the seeded `@everyone` role, member roles, channel overwrites, and `audit_log`.
- Added role store/domain CRUD, hierarchy, default-role protections, decimal-string permissions, and audit rows.
- Added the effective permission resolver, role caching/invalidation, authority, and channel-overwrite resolution.
- Added role REST routes and `role.create`/`role.update`/`role.delete` gateway events.
- Replaced the permission stub across rooms, channels, members, and messages; hidden channels now look absent and events are audience-filtered live and at replay.
- Added operator `nest member roles` and `nest member role add/remove` commands because the pinned contract has no assignment endpoint.
- Added store/domain/permissions/HTTP/gateway tests and `docs/roles.md`; updated messages/gateway/auth/architecture/security/deployment/README/PLAN docs.
- Kick/ban/timeout and `member.remove` remain blocked by missing protocol endpoints and are recorded gaps.
- Commits: `5c34f90` role schema/store, `79904d8` resolver, `d76da38` role API, `5552558` enforcement/audiences, `812bbf6` docs/hand-off, plus this CI note. CI run `48175237634` passed.

### 2026-12-08 — N06 invites and members
- Added migration `0005_invites_members` with hashed invite codes and member profile columns.
- Added `internal/invite` code generation/hashing and store create/list/revoke/atomic redemption.
- Added `nest invite create/list/revoke` operator commands; left HTTP invite CRUD out because the pinned contract has none.
- Added `auth.registration = "invite"` with `registration_closed`/`invalid_invite` semantics and transactional redemption.
- Added the member store projection, domain service, list/get/nickname REST routes, and permissions.
- Added `member.add`/`member.update` gateway dispatches and the self `member.add` after a fresh READY.
- Added store/domain/HTTP/auth/gateway tests, `docs/members.md`, and updated auth/architecture/gateway/security/deployment/README/PLAN docs.
- Commits: `372ccc1` invites, `daa9d37` invite gate, `a95fae2` members, `0179437` gateway member events, `837a15a` invite rate limit, `7785d76` docs/hand-off. CI run `48162794236` passed.

### 2026-12-08 — N05 text messaging
- Added migration `0004_messages` and message/mention store operations with channel-ordered pagination.
- Added message domain validation, nonce replay/conflict, slowmode, embeds, mention parsing, and author/manage edit-delete rules.
- Added message REST endpoints with channel-scoped cursors, attachment/reaction empty arrays, and a member message-send baseline.
- Added `message.create`, `message.update`, and `message.delete` gateway dispatches from committed mutations.
- Added message send rate limiting and `Retry-After` propagation for slowmode.
- Added store/domain/HTTP/gateway event tests, including a real Fiber + auth WebSocket event flow.
- Added `docs/messages.md` and updated gateway/security/architecture/README/PLAN docs.
- Commits: `c9a20b0` messages, `f4fa485` docs/hand-off, plus this CI-note commit.

### 2026-12-08 — N04 gateway
- Added the gateway config surface and validation, hub/session lifecycle, version negotiation, and close codes.
- Implemented HELLO, IDENTIFY, READY, heartbeats, live session checks, and graceful shutdown.
- Implemented per-user sequences, bounded replay buffers, single-use hashed resume tokens, replay, and presence.
- Added bounded outbound queues, write deadlines, backpressure closure, and per-source connection rate limiting.
- Wired the Fiber v3 WebSocket route and process shutdown order.
- Added gateway config, auth `CheckSession`, unit/integration tests, and a real Fiber + auth route test.
- Added `docs/gateway.md` and updated architecture, auth, security, deployment, README, and PLAN.
- Commits: `086d672` gateway implementation, `927acdb` heartbeat shutdown reap, `7c201f2` connection-limit fix.

### 2026-12-08 — N03 rooms and channels
- Added `0003_rooms_channels`, the single-owner flag, first-user ownership, and earliest-user promotion.
- Added the v1 permission bitfield, the N03 owner/member stub, and tests.
- Added Fiber-free room/channel domain services with validation and protocol errors.
- Added room/channel store methods, ordering, append positions, conflict-safe room deletion, and idempotent default bootstrap.
- Added owner-only room/channel HTTP endpoints, authenticated reads, cursor pagination, channel room filtering, and explicit null topic updates.
- Added store, domain, permission, and HTTP tests; updated `make check` and race verification.
- Verified the real binary: default `Welcome` room with `general`/`General`, owner CRUD, member `403`, and pagination.
- Commits: `edd7b4e` rooms/channels/owner/bootstrap, `8dd4133` docs/hand-off.

### 2026-12-08 — N02 identity and auth
- Vendored the complete `huginn-protocol` `1.0.0-rc.1` snapshot, recorded `SPEC_SOURCE`, changed `sync-spec` to copy the full snapshot, and added `make spec-check`.
- Replaced the provisional meta shapes with the normative well-known and `NestInfo` documents; fixed the error envelope, spec-version header, and request-ID validation.
- Added migration `0002_auth`, the auth store surface, dedicated auth signing key, and `[auth]`/`public_url` configuration.
- Implemented Ed25519 challenge, registration, and verification, plus EdDSA JWT access tokens and hashed rotating refresh tokens.
- Implemented refresh reuse detection, idempotent logout, bearer middleware, `GET /users/@me`, rate limits, and auth audit events.
- Added unit, store, HTTP, and race tests, then verified the flow against a running binary.
- Added `docs/auth.md` and updated architecture, security, deployment, README, and PLAN.
- Commits: `75f069c` protocol adoption, `17032f2` auth schema/store/config, `70e2788` challenge/register/verify, `c68751f` refresh/logout/middleware, `9e5e52a` docs/hand-off.

### 2026-12-08 — N01 foundation
- Bootstrapped the Go module, Fiber app, config, slog logging, request IDs, recovery, and graceful shutdown.
- Added the SQLite store with WAL, busy timeout, foreign keys, incremental auto-vacuum, embedded migrations, and `nest_meta`/`nest_stats`.
- Added the persisted nest ULID identity and Ed25519 keypair.
- Added health, readiness, nest info, and well-known endpoints with tests.
- Added the non-root Dockerfile, compose stack, env example, and deployment notes.
- Added Makefile, golangci-lint config, CI, README, architecture/security docs, ADR-0001, spec placeholder, and AGPL license.
- Verified `make check`, Docker image build, container run with a persistent volume, and compose health.
- Commits: `375fae0` docs, `dd5a07a` bootstrap, `5195563` store/migrations, `c53053e` endpoints, `8993c7f` packaging, `cf2426c` tooling/CI/docs, `9eec80a` license headers.

### 2026-12-08 — bootstrap docs
- Wrote `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, and `plans/01-foundation.md`.
- No code, tests, or commits.

### 2026-12-08 — license headers
- Removed the AGPL "How to Apply" appendix from `LICENSE`; the file now carries the project notice and the AGPL terms only.
- Added the AGPL-3.0-or-later header to every Go, SQL, shell, Makefile, and Dockerfile source file. The change to `migrations/0001_init.sql` is comment-only; the migration body is unchanged.
- Documented the header requirement in `AGENTS.md` and added it to the definition of done.
- Verified `make check` is green after the change.
