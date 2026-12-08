# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N04 gateway)

## Hand-off

- **Last session:** 2026-12-08 — completed N04 end to end.
- **Current chunk:** N04 — Gateway. **Status: complete.** Do not start N05 until a new session is instructed.
- **Next chunk:** N05 — Text messaging. Its file `plans/05-text-messaging.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test registered a user, opened `/gateway/v1`, read HELLO/READY, and received the first `presence.update` dispatch.
- **What works:**
  - All N02/N03 behavior remains: pinned `1.0.0-rc.1` snapshot, normative meta endpoints, auth, owner/permission stub, rooms/channels, pagination, and default bootstrap.
  - `internal/gateway`: Hub, Session, per-user streams, sequences, bounded replay buffers, resume tokens, presence, connection limits, and graceful shutdown.
  - `/gateway/v1` WebSocket route via `github.com/gofiber/contrib/v3/websocket`, with a working panic recover handler.
  - HELLO advertises version `1`, heartbeat interval/timeout, 1 MiB payload, resume window, and server time.
  - IDENTIFY validates the REST access token, version, and optional resume token. Failures close with `4001` (version), `4002` (token), `4003` (forbidden/banned), or `4000` (malformed/unknown op).
  - READY returns gateway version, opaque session ID, `resumed`, fresh single-use resume token and expiry, heartbeat policy, `last_seq`, and the user summary.
  - Heartbeats: server `HEARTBEAT{seq}` every interval; client `HEARTBEAT{ack_seq}` updates the resume point, is limited to once per second (`4009`), ignores regressions, and missing acks close `4008`.
  - Live session checks each heartbeat: revoked token family -> `4010`, banned user -> `4003`, internal failure -> `1011`. Access-token expiry alone does not close a live session.
  - Dispatch: per-user sequences start at 1, strictly increase, and are replayed with original `seq`. Unknown event types remain forward-compatible by design.
  - Resume tokens are random, single-use, bound to user/session, hashed in memory, and expire with the advertised window. `READY.resumed=false` means refetch through REST; no partial replay.
  - Presence: `presence.update` online/offline per user, online snapshots after READY, multi-device aggregation, and replayable sequence numbers.
  - Backpressure: bounded outbound queue, write deadlines, and `4009` close for clients that stop reading.
  - Shutdown closes every gateway session with `4011` and waits before SQLite closes.
  - Connection handshakes are rate-limited per direct source with `429 rate_limited` and `Retry-After`.
  - Config: `[gateway]` settings with `HUGINN_GATEWAY_*` overrides; example TOML/env updated.
  - Tests: gateway unit/integration tests with a real WebSocket client, Fiber listener + real auth route test, config validation, and auth `CheckSession` coverage.
  - Docs: new `docs/gateway.md`; updated architecture, auth, security, deployment, README, and PLAN.
- **What is stubbed/broken:**
  - Sequence numbers and resume state are in memory. A process restart loses them; every client gets `READY.resumed=false` and must refetch. The protocol says sequences never reset; persistence is a recorded gap, not solved in N04.
  - Only `presence.update` is dispatched. Room/channel REST mutations from N03 still publish nothing; message/reaction/typing/member/role/voice events are later chunks.
  - `VOICE_SIGNAL` is rejected with `4000` because media is disabled until N10/N11.
  - Origin checking is permissive (desktop client, no browser origin). A web deployment needs an allowlist at the proxy or adapter.
  - Gateway connection limiting is process-local and keyed on the direct peer address; behind a proxy all clients share the proxy bucket.
  - No per-user device/session cap and no gateway metrics.
  - Live revocation is detected on the next heartbeat (up to `heartbeat_interval` delay), not instantly.
  - Presence only emits `online`/`offline`; gateway v1 has no client presence input for idle/dnd. Unknown statuses remain forward-compatible.
  - Resume buffers are capped at 1024 events per user and trimmed by the resume window. A slow/old resume is refused rather than partially replayed.
  - `Hub.Publish`/`PublishToUser` do not authorize recipients beyond nest scope. N05 must add `VIEW_CHANNEL` filtering at enqueue and replay time.
  - No compression; no gateway request/token logging (by design).
  - CI runs `48144469377` and `48154773245` passed on `main` for the N04 pushes (`make check` on Ubuntu with Go 1.27.x).
- **Next task:** materialize `plans/05-text-messaging.md`, then start N05 task 1. N05 owns message schema, ULIDs, pagination (before/after/around), send/edit/delete, mentions, read states, unread counts, and `MESSAGE_*`/typing dispatches. Reuse the gateway hub; add audience authorization before publishing.
- **Traps:**
  - `github.com/gofiber/fiber/v3/middleware/recover` shadows the builtin `recover`; it is imported as `fiberrecover` in `internal/http`. Do not rename it back.
  - Contrib WebSocket `RecoverHandler` is a deferred function that must call `recover()` itself. A handler that logs unconditionally logs on every normal close.
  - Network deadlines must use real `time.Now()`, not the injected hub clock. Tests use a fixed protocol clock; using it for `SetReadDeadline` expires the deadline immediately.
  - READY and replay are enqueued under the hub lock before the session joins the live stream. This preserves READY-before-DISPATCH and prevents live events from overtaking replay. Do not add the session earlier.
  - Presence events consume sequence numbers. Tests must not assume the first dispatch after READY is an application event.
  - Resume tokens are single-use and their stored `LastAck` is refreshed when the old session is removed. If a resume arrives before the old connection is reaped, duplicates are possible (at-least-once); clients dedupe by `seq`.
  - `Session.Close` is first-call-wins. Shutdown sends `4011` only if the session has not already been closed for another reason.
  - The client heartbeat rate limit uses the injected clock in tests and `time.Now` in production via the hub clock. Keep that distinction in mind when adding gateway tests.
  - The gateway route checks for an upgrade before rate limiting and returns `400 invalid_request` for plain HTTP, not 426.
  - `Hub.Publish` validates event names and marshals payloads; it is nest-scoped. N05 needs channel-scoped authorization and must filter replay too.
  - A user stream is retained in memory after disconnect so resume can work; the event buffer is trimmed, the stream/map entry is not. This is bounded by users in one nest but is not evicted.
  - `READY.session_id` (prefix `gws_`) is diagnostic only; resume uses the separate opaque token.
  - `VOICE_SIGNAL` is recognized but rejected; do not add media behavior before N10.
  - `go.mod` now depends on `github.com/gofiber/contrib/v3/websocket` and `github.com/fasthttp/websocket`. Fiber v3's old README path `fiber/v3/middleware/websocket` does not exist.
  - Gateway handlers close sessions explicitly; contrib leaves a normally returned socket open by design.
  - `Hub.Shutdown` is called from a SIGTERM goroutine and again after `app.Listener` returns. It must stay before `st.Close()`.
  - The real-binary smoke test is not committed; use a temporary client or the gateway tests.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - `curl -i localhost:8080/gateway/v1` should return `400 invalid_request` for a non-WebSocket request.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N04 commits.
- **Open questions / protocol gaps:**
  - Should user gateway sequences and resume state persist across process restarts? The protocol says sequences never reset; current implementation resets and signals `resumed=false`. Decide before message history matters in N05.
  - Should N03 room/channel REST mutations publish `room.*`/`channel.*` dispatches in N05 or a follow-up?
  - What is the operator policy for browser origin allowlists and trusted proxies on the gateway?
  - How should idle/dnd presence be supplied? v1 has no client presence opcode; a future REST or gateway input is needed.
  - Should there be a per-user maximum device/session count?
  - How often should live revocation be checked? Current: every heartbeat (default 30s).
  - Should resume history be larger than 1024 events or byte-capped?
  - Persisting connection/rate-limit state across restarts and multiple instances is future work.
  - Remaining from earlier chunks: invite redemption N06, full permissions N07, attachments N08, retention N09, voice N10, video N11, Lua N12, proxy client-address config, audit retention, and distributed rate limits.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; `origin/main` synced through N04 |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth`, `0003_rooms_channels` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit |
| Owner + permissions | first user owner; N03 stub resolver |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N04 run passed on `main` |
| Completed chunks | N01, N02, N03, N04 |
| Next chunk file | `plans/05-text-messaging.md` not materialized |

## Session log

### 2026-12-08 — N04 gateway
- Added the gateway config surface and validation, hub/session lifecycle, version negotiation, and close codes.
- Implemented HELLO, IDENTIFY, READY, heartbeats, live session checks, and graceful shutdown.
- Implemented per-user sequences, bounded replay buffers, single-use hashed resume tokens, replay, and presence.
- Added bounded outbound queues, write deadlines, backpressure closure, and per-source connection rate limiting.
- Wired the Fiber v3 WebSocket route and process shutdown order.
- Added gateway config, auth `CheckSession`, unit/integration tests, and a real Fiber + auth route test.
- Added `docs/gateway.md` and updated architecture, auth, security, deployment, README, and PLAN.
- Commits: `086d672` gateway implementation, `927acdb` heartbeat shutdown reap, `7c201f2` gateway connection-limit fix, plus this docs/hand-off commit.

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
