# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N06 invites and members)

## Hand-off

- **Last session:** 2026-12-08 — completed N06 end to end.
- **Current chunk:** N06 — Invites and members. **Status: complete.** Do not start N07 until a new session is instructed.
- **Next chunk:** N07 — Roles, permissions, moderation. Its file `plans/07-roles-permissions.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test covered invite creation, invite-only registration, member list/get/nickname, and member gateway events. CI run `48162794236` passed on `main` for the N06 push (`make check` on Ubuntu).
- **What works:**
  - All N01–N05 behavior remains: pinned `1.0.0-rc.1` snapshot, meta/auth/rooms/channels/messages, gateway lifecycle/resume/presence, and message dispatches.
  - Migration `0005_invites_members`: `invites` (`id`, `code_hash`, nullable `created_by`, `created_at`, nullable `expires_at`, `max_uses`, `uses`, nullable `revoked_at`) plus `users.nickname` and `users.timeout_until`.
  - `internal/invite`: 24 random bytes → 32-character unpadded base64url; SHA-256 hash; whitespace normalization.
  - Operator commands:
    - `nest invite create [--expires 168h] [--max-uses 1]` prints the code once.
    - `nest invite list [--limit 50]` prints metadata, uses, and active/expired/exhausted/revoked status.
    - `nest invite revoke <invite_id>` is idempotent.
  - Registration modes: `open`, `invite`, `closed` via `[auth] registration` / `HUGINN_AUTH_REGISTRATION`.
    - `invite` requires a code; missing/blank → `403 registration_closed` with `details.invite_required=true`; unknown/expired/exhausted/revoked → `403 invalid_invite`.
    - The invite is consumed in the same transaction as the challenge and account insert; any failure rolls back both.
    - `open` ignores a supplied code; `closed` rejects every registration.
  - Members:
    - `GET /api/v1/nest/members` with `limit` 1–100 and opaque scoped cursors ordered by `(created_at, id)`.
    - `GET /api/v1/nest/members/{user_id}`.
    - `PATCH /api/v1/nest/members/{user_id}` with `{"nickname": string|null}`. Self or `MANAGE_ROLES`; trimmed 1–64 characters; null clears; omitted field is `400`.
    - Member JSON matches the pinned schema: `user` is a `UserSummary`, `joined_at` is the account `created_at`, `roles` is `[]`, `timeout_until` is null, `is_owner` is the single-owner flag.
  - Gateway:
    - `member.add` with the full REST `Member` after a committed registration.
    - `member.update` with the full REST `Member` after a committed nickname change.
    - A fresh non-resumed `READY` is followed by the user's own `member.add`, as required by `spec/docs/events.md`.
  - Tests: invite generation/hash, store create/list/revoke/consume/rollback, invite-mode auth and HTTP, member store/domain/HTTP, member gateway payloads, and the self-member-add/resume behavior.
  - Docs: new `docs/members.md`; updated auth, architecture, gateway, security, deployment, README, PLAN, `.env.example`, `nest.example.toml`, and this hand-off.
- **What is stubbed/broken:**
  - The pinned protocol has **no invite management HTTP endpoints**. N06 deliberately does not invent them; `nest invite` is the operator surface. If the protocol adds them, reuse the same store.
  - No leave, kick, ban, or self-remove endpoint exists in N06. `member.remove` has a schema but is never emitted. N07 moderation owns the first trigger.
  - `Member.roles` is always `[]`. Role CRUD, role assignment, and timeout updates are N07.
  - `PATCH /api/v1/users/@me` (profile/display-name/avatar updates) is still not implemented.
  - Member events are nest-scoped (correct per the contract), but message events remain nest-wide under the permission stub.
  - Invite create/list/revoke do not write audit rows; `invites.created_by` is therefore always null today.
  - `nest invite list` is a single capped page (1–100), not cursor paginated.
  - Invite codes cannot be recovered after creation; only hashes are stored.
  - A fresh invite-only nest has no first-user exemption; the operator must create an invite first.
  - Every fresh gateway session emits its own `member.add`; clients must tolerate the duplicate on multi-device connects.
  - Gateway sequences/resume remain in-memory; a restart rejects resume and resets streams.
- **Next task:** materialize `plans/07-roles-permissions.md`, then start N07 task 1. N07 owns the real permission resolver, roles, member role assignment, channel overwrites, kick/ban/timeout, audit log, and `member.remove`.
- **Traps:**
  - Migration `0005_invites_members` adds `users.nickname` and `users.timeout_until`; member store queries depend on both.
  - `store.RegisterUser` consumes the invite before public-key/username checks. This avoids leaking username existence to invalid-invite callers. The transaction rolls back the invite and challenge on every later failure.
  - `invite.Hash` normalizes surrounding whitespace. Always hash through the package; do not hash raw request strings separately.
  - Auth config uses two booleans: `RegistrationOpen` and `InviteRequired`. Both true is rejected in `auth.New`. `main` maps `open`/`invite`/`closed`; any other mode is rejected by config validation.
  - Registering in `open` mode ignores `invite_code`; do not consume an invite there.
  - Registration rate limits run before the invite presence check, so missing-code attempts are counted. Do not move the invite check back ahead of `allow`/`allowKey`.
  - `memberJSON` is the single REST/gateway representation. `http.MemberPayload` exposes it to `main` for the gateway `MemberLoader`; do not create a second shape.
  - Any construction of `gateway.New` that needs self membership must set `MemberLoader`. The real `main` and the HTTP test env do; other gateway unit tests can leave it nil.
  - The self `member.add` is emitted in `Hub.attach` only when `!resumed`. It is appended to the user's buffered stream, so it also reaches other sessions of that user.
  - `dialGateway` reads only `READY`. The next dispatch on a fresh session is normally the self `member.add`, then presence; tests must use `readGatewayEvent` or account for the order.
  - `member.update` is published only after a committed nickname update. A failed patch emits nothing.
  - Member list cursors use scope `members`; a cursor from rooms/channels is rejected.
  - `roles` must serialize as `[]`, never null. Keep the nil guard in `memberJSON` and the store projection.
  - Nickname length is measured in runes after trimming; the SQLite CHECK is a second line of defense.
  - `nest invite create` prints the code to stdout and a warning to stderr. Never add the code to logs, audit details, or error messages.
  - `nest invite` commands load config, open the database, and run migrations. They need the same data-directory permissions as `serve`.
  - `cmd/nest` command dispatch is now `serve` (default), `invite`, `version`, `help`. There are no global flags.
  - Do not bake the invite code into a URL in server code; the client owns invite links and the protocol does not define one on the nest.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `./bin/nest invite create --expires 168h --max-uses 1`
  - `./bin/nest invite list`
  - `./bin/nest invite revoke <invite_id>`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Member endpoints require a bearer token; use the auth flow or HTTP tests.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N06 commits.
- **Open questions / protocol gaps:**
  - Invite management has no REST surface. Decide whether a future protocol minor adds owner-only invite endpoints or keeps invites operator-only.
  - Should invite create/revoke be audited? Today only registration is audited.
  - Should the first account bypass the invite gate on a fresh invite-only nest? Current policy says no.
  - `member.remove` needs a trigger and audience definition from N07 moderation.
  - Role assignment is read-only in the pinned Member schema; N07 must define how `roles` is populated and rendered.
  - Read-state/unread and typing triggers remain missing from the protocol.
  - Message events still need channel audience filtering in N07.
  - Should the 120/min message limit be configurable?
  - Gateway sequence/resume persistence, trusted proxy config, and audit retention remain open.
  - Remaining earlier gaps: roles/permissions N07, attachments/reactions N08, retention N09, voice N10, video N11, Lua N12.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; N06 is pushed to `origin/main` |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth`, `0003_rooms_channels`, `0004_messages`, `0005_invites_members` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit, open/invite/closed registration |
| Owner + permissions | first user owner; stub `VIEW_CHANNEL \| SEND_MESSAGES` for members |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence, message/member dispatches |
| Messages | CRUD, nonce idempotency, slowmode, embeds, mentions, before/after/around |
| Invites | hashed codes, expiry, uses, revocation, CLI operator commands, invite-only registration |
| Members | list/get/nickname update, join-time ordering, gateway add/update |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N06 run `48162794236` passed on `main` |
| Completed chunks | N01, N02, N03, N04, N05, N06 |
| Next chunk file | `plans/07-roles-permissions.md` not materialized |

## Session log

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
