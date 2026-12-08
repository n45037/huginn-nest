# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N03 rooms and channels)

## Hand-off

- **Last session:** 2026-12-08 — completed N03 end to end.
- **Current chunk:** N03 — Rooms and channels. **Status: complete.** Do not start N04 until a new session is instructed.
- **Next chunk:** N04 — Gateway. Its file `plans/04-gateway.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test covered default rooms/channels, owner room/channel creation, member `403 forbidden`, and room pagination.
- **What works:**
  - All N02 behavior remains: vendored `1.0.0-rc.1` snapshot, normative meta endpoints, auth flow, rate limits, audit, and the single-owner migration.
  - Migration `0003_rooms_channels`: `users.is_owner`, single-owner partial unique index, promotion of the earliest pre-existing user, `rooms`, and `channels`.
  - First registered account becomes owner; `store.User.IsOwner` and auth principals carry the flag. `GET /users/@me` does not expose it yet.
  - `internal/permissions`: all 14 v1 bits, `Set.Has`, and the N03 stub (owner = all bits; other members = `VIEW_CHANNEL` only).
  - `internal/domain`: Fiber-free room/channel validation and CRUD with protocol errors.
  - Room endpoints: `GET/POST /api/v1/nest/rooms`, `GET/PATCH/DELETE /api/v1/nest/rooms/{room_id}`. Owner-only management, authenticated reads.
  - Channel endpoints: `GET/POST /api/v1/nest/channels`, `GET/PATCH/DELETE /api/v1/nest/channels/{channel_id}`. Optional `room_id` filter, authenticated reads, owner-only management.
  - Validation: trimmed 1–100 character names, topic up to 1024, positions 0–1000 with append-by-default, slowmode 0–21600, `nsfw`, `text`/`voice`/`video` types, explicit `null` topic clears it, room/type immutable on update.
  - Ordering: rooms by `(position, id)`; channels by `(room.position, channel.position, id)`.
  - Cursor pagination: `limit` 1–100 (default 50), opaque base64url offset cursors scoped to rooms or `channels:<room_id>`, `next`/`prev`/`has_more`, and `400 invalid_cursor` for malformed or cross-scope cursors.
  - Room deletion returns `409 conflict` with `{resource:"room", id}` when channels remain; empty rooms return `204`.
  - Default bootstrap runs once at startup and records `nest_meta.community_bootstrapped`: room `Welcome`, text channel `general` with topic `Say hello.`, voice channel `General`. Deleting them does not recreate them.
  - Tests: store CRUD/ordering/pagination/bootstrap, domain validation, owner/permission flags, HTTP CRUD/ownership/pagination/error envelopes, and auth regression tests.
  - Docs updated: architecture, auth owner note, README, PLAN, this hand-off.
- **What is stubbed/broken:**
  - Permissions are a stub. Non-owner members always get `VIEW_CHANNEL`; roles, channel overwrites, `ADMINISTRATOR`, and the default `@everyone` role are N07. Do not treat the stub as final authorization.
  - Hidden channels do not exist yet; all channels are visible to authenticated members. N07 adds overwrites and `404` hiding.
  - No gateway events for room/channel create/update/delete; N04 publishes nothing yet.
  - No messages/attachments tables, so channel deletion removes only the channel row. N05/N08 must add message cascades and deferred attachment cleanup.
  - No owner transfer API. If the owner account is banned or deleted (deletion is not exposed in v1), the nest is left without an active owner.
  - Cursors are offset-based and never expire; the protocol permits expiry but does not require it. Large offsets are linear scans.
  - Rate limiting still covers only auth endpoints, not room/channel mutations.
  - `PATCH /api/v1/users/@me`, member listing, roles, invites, moderation, retention, voice, video, and Lua remain unimplemented.
  - CI run `48144209601` passed on `main` for the N03 push (`make check` on Ubuntu with Go 1.27.x).
- **Next task:** materialize `plans/04-gateway.md`, then start N04 task 1. N04 owns the WebSocket endpoint, handshake, hub, sessions, sequence numbers, resume, presence, and backpressure. Reuse the auth `Authenticate` path; do not add REST fields.
- **Traps:**
  - The first registered user is the owner. Migration `0003` promotes the earliest existing user by `(created_at, id)`; the partial unique index `users_single_owner_idx` prevents a second owner.
  - `users.is_owner` is internal in N03. Do not add it to `UserProfile`/`UserSummary`; the protocol exposes ownership through the member schema in N06.
  - `permissions.ForUser` is a temporary stub. N07 must replace it; never copy the stub into a second resolver.
  - `nest_meta.community_bootstrapped` is the only reason defaults are not recreated. Deleting the marker recreates `Welcome`/`general`/`General` on the next start.
  - Room deletion checks channels inside a transaction and the FK is `ON DELETE RESTRICT`; both paths must stay.
  - Cursor scope is part of the payload. A rooms cursor used on channels, or an unfiltered channels cursor used with `room_id`, is rejected as `invalid_cursor`.
  - `limit` and `cursor` validation happens in the HTTP layer; domain guards repeat the bounds.
  - `nullableString` is required for `topic` updates. A plain `*string` cannot distinguish omitted from explicit `null`.
  - `requirePermission` returns `fiber.ErrForbidden` so the error handler writes the envelope. Do not return `writeAPIError(...)` from a guard and then continue: it returns nil after writing and the handler would overwrite the response.
  - Community routes are registered only when both auth and community services are wired. Tests that build `http.Options` without `Community` intentionally do not see them.
  - Append positions stop at 1000; duplicate positions are allowed and tie-break by ID.
  - `video` channels are accepted and stored even though `features.video` is false; media support is N11.
  - Use `internal/protocol.FormatTimestamp` for all wire timestamps; room/channel times are truncated to milliseconds before storage.
  - The channel list join orders by the owning room position. Do not order only by channel position.
  - Store tests use temporary SQLite files and `migrations.FS`; no external services.
  - `make sync-spec` needs `huginn-protocol/dist/spec-snapshot`; do not hand-edit `spec/`.
  - Docker/CI use the same `make check`; the new migration must remain forward-only.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Rooms/channels require a bearer token; use the auth flow or the HTTP tests.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N03 commits.
- **Open questions / protocol gaps:**
  - Default community names are not protocol-defined. Current choice: room `Welcome`, text `general` (`Say hello.`), voice `General`.
  - Should a new room/channel default to append position or `0`? Current: append to the end, capped at 1000.
  - The default `@everyone` permission baseline is undefined by the protocol. The N03 stub grants `VIEW_CHANNEL` to every authenticated member; N07 must choose and document the real baseline.
  - Ownership transfer and owner-account deletion policy are undefined for v1.
  - Cursor expiry and byte-based pagination limits remain future work.
  - Hidden/private rooms are not modeled; only channel overwrites are described by the protocol.
  - Gateway room/channel events and sequence numbers are N04 decisions.
  - Invite gate semantics remain from N02: closed registration rejects everything until N06.
  - Access-token lifetime is whole Unix seconds, up to one second shorter than configured.
  - Trusted-proxy/client-address handling for rate limits remains undefined.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; `origin/main` synced through N03 |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth`, `0003_rooms_channels` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit |
| Owner + permissions | first user owner; N03 stub resolver |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N03 run passed on `main` |
| Completed chunks | N01, N02, N03 |
| Next chunk file | `plans/04-gateway.md` not materialized |

## Session log

### 2026-12-08 — N03 rooms and channels
- Added `0003_rooms_channels`, the single-owner flag, first-user ownership, and earliest-user promotion.
- Added the v1 permission bitfield, the N03 owner/member stub, and tests.
- Added Fiber-free room/channel domain services with validation and protocol errors.
- Added room/channel store methods, ordering, append positions, conflict-safe room deletion, and idempotent default bootstrap.
- Added owner-only room/channel HTTP endpoints, authenticated reads, cursor pagination, channel room filtering, and explicit null topic updates.
- Added store, domain, permission, and HTTP tests; updated `make check` and race verification.
- Verified the real binary: default `Welcome` room with `general`/`General`, owner CRUD, member `403`, and pagination.
- Commits: `edd7b4e` rooms/channels/owner/bootstrap, `8dd4133` docs/hand-off, plus the CI-note commit.

### 2026-12-08 — N02 identity and auth
- Vendored the complete `huginn-protocol` `1.0.0-rc.1` snapshot, recorded `SPEC_SOURCE`, changed `sync-spec` to copy the full snapshot, and added `make spec-check`.
- Replaced the provisional meta shapes with the normative well-known and `NestInfo` documents; fixed the error envelope, spec-version header, and request-ID validation.
- Added migration `0002_auth`, the auth store surface, dedicated auth signing key, and `[auth]`/`public_url` configuration.
- Implemented Ed25519 challenge, registration, and verification, plus EdDSA JWT access tokens and hashed rotating refresh tokens.
- Implemented refresh reuse detection, idempotent logout, bearer middleware, `GET /users/@me`, rate limits, and auth audit events.
- Added unit, store, HTTP, and race tests, then verified the flow against a running binary.
- Added `docs/auth.md` and updated architecture, security, deployment, README, and PLAN.
- Commits: `75f069c` protocol adoption, `17032f2` auth schema/store/config, `70e2788` challenge/register/verify, `c68751f` refresh/logout/middleware, `9e5e52a` docs/hand-off; pushed to `origin/main`.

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
