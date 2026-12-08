# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N05 text messaging)

## Hand-off

- **Last session:** 2026-12-08 — completed N05 end to end.
- **Current chunk:** N05 — Text messaging. **Status: complete.** Do not start N06 until a new session is instructed.
- **Next chunk:** N06 — Invites and members. Its file `plans/06-invites-members.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test registered a user, created a room/channel, sent/listed/edited/deleted a message, and returned the expected empty attachment/reaction arrays.
- **What works:**
  - All N01–N04 behavior remains: pinned `1.0.0-rc.1` snapshot, meta/auth/rooms/channels, gateway lifecycle/resume/presence.
  - Migration `0004_messages`: `messages` and `message_mentions`, unique `(author_id, nonce)`, channel/author foreign keys, soft `reply_to`, embeds JSON, millisecond timestamps, and channel ordering index.
  - `internal/store`: create/get/update/delete messages, nonce lookup, last-author send time, paged `newest`/`before`/`after`/`around`, author hydration, and batched mention hydration.
  - `internal/domain`: message validation, embed validation, nonce replay/conflict, slowmode, reply soft references, mention parsing, and author-or-manage edit/delete checks.
  - REST endpoints:
    - `GET/POST /api/v1/channels/{channel_id}/messages`
    - `GET/PATCH/DELETE /api/v1/channels/{channel_id}/messages/{message_id}`
  - Message JSON matches the pinned schema: `msg_` ULID, full author summary, `embeds`, empty `attachments`/`reactions`, mention summaries, `reply_to`, `mention_everyone`, exact millisecond timestamps, and null `edited_at`.
  - Nonce idempotency: same content returns the original with `200`; a conflicting reuse returns `409 nonce_conflict` with `details.message_id`.
  - Slowmode returns `429 rate_limited` with `Retry-After` and `details.retry_after`.
  - A process-local message send limit of 120 per member per minute returns the same `429` shape.
  - Embeds: up to 10, HTTPS-only URLs, type/length checks, gif required fields, no fetching/proxying.
  - Mentions: `@username` resolves to embedded `UserSummary` snapshots; unknown names stay plain text; `@everyone` is honored only with `MENTION_EVERYONE` (owner under the stub).
  - Pagination: opaque channel-bound cursors, at most one selector, `limit` 1–100, oldest-to-newest items, `prev` older/`next` newer, invalid/cross-channel/evicted cursors produce `400 invalid_cursor`.
  - Edits set `edited_at` even for no-ops; attachments are immutable; empty content is allowed only when embeds remain.
  - Delete is idempotent for a visible channel; author or `MANAGE_MESSAGES` only.
  - Gateway dispatches: `message.create`, `message.update` with the exact REST `Message`, and `message.delete` with `{channel_id,message_id}`. Idempotent replays and absent deletes publish nothing.
  - Permission stub baseline updated to `VIEW_CHANNEL | SEND_MESSAGES` for non-owner members.
  - Tests: store CRUD/pagination/cascades, domain validation/idempotency/mentions/embeds, HTTP CRUD/permissions/pagination/slowmode, gateway event payload integration, and auth/gateway regressions.
  - Docs: new `docs/messages.md`; updated architecture, gateway, security, README, PLAN, and this hand-off.
- **What is stubbed/broken:**
  - Read states and unread counts are **not implemented**: the pinned protocol has no REST or gateway surface for them. No endpoint or field was invented. They remain a contract gap.
  - Typing is not emitted: `typing.start` has a dispatch schema but no client opcode or REST trigger in v1.
  - Attachments and reactions are N08. Responses use empty arrays; non-empty `attachment_ids` return `400 invalid_request`. Message delete cascades only mentions today.
  - Role mentions and role mentionability are N07. No role mention payload exists yet.
  - Message events are published nest-wide because the permission stub grants every member `VIEW_CHANNEL`. N07 must add channel audience filtering at enqueue and replay.
  - No FTS/search surface exists in the pinned contract.
  - Nonce rows are retained forever, exceeding the protocol’s 24-hour minimum. A future cleanup can prune them after the idempotency window.
  - Message send limiting is process-local and hardcoded at 120/min; no config or shared store.
  - Pagination cursors do not expire. An evicted cursor returns `invalid_cursor`.
  - `around` uses a half-before/half-after heuristic and may shift the split when one side is short.
  - Channel/room deletion does not emit per-message delete events (protocol says the channel/room event covers it), but those channel/room events are not emitted yet either.
  - Gateway sequences/resume remain in-memory; a restart rejects resume and resets streams.
  - CI run `48158312530` passed on `main` for the N05 push (`make check` on Ubuntu with Go 1.27.x).
- **Next task:** materialize `plans/06-invites-members.md`, then start N06 task 1. N06 owns invite codes, expiry/uses, join/leave flows, member list, basic owner/member roles, and the invite gate deferred from N02.
- **Traps:**
  - SQLite message pagination compares protocol timestamp **strings**, not `time.Time`. Always bind `protocol.FormatTimestamp(cursor.CreatedAt)`; binding a Go time gives lexicographic mismatches.
  - `Store.ListMessages` passes `limit+1` and callers trim; `HasOlder`/`HasNewer` must reflect the extra row. Do not move trimming into `queryMessages` without adjusting both flags.
  - `CreateMessage` uses `ON CONFLICT(author_id, nonce) DO NOTHING`; zero rows affected means `ErrNonceExists`. The domain then re-fetches and compares content.
  - Nonce replay equality includes channel, content, raw normalized embeds, and `reply_to`. A replay in another channel is a conflict.
  - Slowmode is checked after nonce replay and before mention parsing; a replay never consumes slowmode.
  - Whitespace-only content is valid only when at least one embed exists.
  - Message embeds are raw JSON arrays. Always normalize nil to `[]`; never emit null.
  - `messageUpdateRequest` uses `optionalEmbeds` to distinguish absent, `[]`, and invalid `null`. A plain slice cannot tell absent from empty.
  - `messageJSON` is the single REST/gateway representation. Do not create a second event shape.
  - Gateway publish happens after commit. Do not publish for an idempotent nonce replay or a delete that removed nothing.
  - `writeDomainError` sets `Retry-After` from `Error.RetryAfter`; slowmode relies on it.
  - Message send rate limiting is in `internal/http/ratelimit.go`, keyed by user ID, and runs before body validation. Invalid requests still count.
  - Mention parsing uses `@username` with a preceding non-username boundary; `@everyone` is reserved even if a user named `everyone` exists.
  - The non-owner baseline now includes `SEND_MESSAGES`; older N03 docs describe the earlier `VIEW_CHANNEL`-only stub.
  - The gateway test helper `dialGateway` returns both the connection and parsed READY; callers must not read READY again.
  - Deletes are idempotent for a visible channel. A message ID that belongs to another channel looks absent; malformed IDs are `400`.
  - Store message timestamps and cursor comparisons are UTC millisecond strings; keep `protocol` helpers.
  - `UsersByIDs`/mention `IN` SQL builds placeholders from slice length and carries a `gosec` suppression. Values stay parameterized.
  - The message limiter and pagination cursors are per-process; restart clears counters and cursors still work while messages exist.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Message endpoints require a bearer token; use the auth flow or HTTP tests.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N05 commits.
- **Open questions / protocol gaps:**
  - Read-state/unread contract is missing. Decide the protocol surface before implementing UI unread badges.
  - Typing trigger is missing. A REST or gateway client input must be defined in `huginn-protocol` before the server emits `typing.start`.
  - Should message events be channel-filtered before N07, or wait for the real permission resolver?
  - How should invite/member chunks handle the first-owner transfer and member removal?
  - Should nonce rows be pruned after 24h? Need a cleanup worker or retention policy.
  - Should the 120/min message limit be configurable? The protocol only defines slowmode.
  - Cursor expiry and `around` split policy are implementation-defined today.
  - FTS/search is not in the pinned REST surface.
  - Remaining earlier gaps: invites N06, roles/permissions N07, attachments/reactions N08, retention N09, voice N10, video N11, Lua N12, gateway sequence persistence, trusted proxy config, audit retention.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; `origin/main` synced through N05 |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth`, `0003_rooms_channels`, `0004_messages` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit |
| Owner + permissions | first user owner; stub now `VIEW_CHANNEL | SEND_MESSAGES` for members |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence |
| Messages | CRUD, nonce idempotency, slowmode, embeds, mentions, before/after/around, gateway events |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N05 run passed on `main` |
| Completed chunks | N01, N02, N03, N04, N05 |
| Next chunk file | `plans/06-invites-members.md` not materialized |

## Session log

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
