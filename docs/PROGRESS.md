# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N07 roles and permissions)

## Hand-off

- **Last session:** 2026-12-08 — completed N07.
- **Current chunk:** N07 — Roles, permissions, moderation. **Status: complete for the normative scope.** Kick/ban/timeout and `member.remove` are blocked by missing protocol endpoints. Do not start N08 until a new session is instructed.
- **Next chunk:** N08 — Attachments and reactions. Its file `plans/08-attachments-reactions.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test covered role CRUD, hierarchy, CLI assignment, hidden-channel visibility, gateway role events, and live message audience filtering. CI run `48175237634` passed on `main` for the N07 push.
- **What works:**
  - All N01–N06 behavior remains.
  - Migration `0006_roles_permissions`: `roles`, `member_roles`, `channel_role_overwrites`, `channel_member_overwrites`, and `audit_log`.
  - The default `@everyone` role is seeded at position 0 with `VIEW_CHANNEL | SEND_MESSAGES` (`"3"`), cannot be assigned, and cannot be renamed, moved, or deleted.
  - Role API:
    - `GET/POST /api/v1/nest/roles`
    - `GET/PATCH/DELETE /api/v1/nest/roles/{role_id}`
    - Decimal-string permissions with the full uint64 range, lowercase `#RRGGBB` colors, positions 0–1000, hoist/mentionable flags, and desc-position pagination.
  - Hierarchy:
    - `MANAGE_ROLES` is required for role mutations.
    - Non-owner, non-administrator actors must keep the target role and any new position strictly below their highest role position.
    - The owner and `ADMINISTRATOR` bypass hierarchy.
  - Resolver (`internal/permissions`):
    - Owner gets every bit.
    - Otherwise: default role OR assigned roles; `ADMINISTRATOR` grants all and skips overwrites; then role overwrites; then the member overwrite; deny wins inside a tier.
    - Role list is cached and invalidated on role mutations; member assignments and overwrites are read per request.
    - `Authority` exposes highest position and administrator state.
    - `ViewableChannels` supplies the replay filter.
  - Enforcement:
    - Hidden channels are omitted from lists, return `404` from get/message routes, and their events are not delivered.
    - `SEND_MESSAGES`, `MANAGE_MESSAGES`, and `MENTION_EVERYONE` are resolved per channel.
    - Room/channel CRUD requires `MANAGE_CHANNELS`; member nickname changes require self or `MANAGE_ROLES`.
  - Gateway:
    - `role.create` and `role.update` carry the exact REST `Role`; `role.delete` carries `{role_id}`.
    - Channel-scoped message events are delivered only to streams with `VIEW_CHANNEL`, checked at live publish and again at replay.
    - `Member.roles` is hydrated from `member_roles` in REST and member events.
  - Operator commands (no wire endpoint exists):
    - `nest member roles <user_id>`
    - `nest member role add <user_id> <role_id>`
    - `nest member role remove <user_id> <role_id>`
    - CLI assignments write `audit_log` rows with a null actor.
  - Audit rows are written for role create/update/delete and CLI assignment.
  - Tests cover role store/domain/HTTP CRUD, hierarchy, default protections, full uint64 permissions, resolver matrices, overwrite precedence, cache invalidation, hidden-channel REST behavior, per-channel send/manage/mention, gateway live audience, and replay filtering.
  - Docs: new `docs/roles.md`; updated members, messages, auth, architecture, gateway, security, deployment, README, PLAN, and this hand-off.
- **What is stubbed/broken:**
  - The pinned protocol has **no role-assignment endpoint**. `Member.roles` is read-only on the wire; N07 uses `nest member role` commands. CLI assignments do **not** emit `member.update`, because the command runs outside the server process.
  - There is **no channel-overwrite schema or endpoint**. The store and resolver support overwrites, but no HTTP surface exists.
  - There are **no kick, ban, or timeout endpoints** and no defined `member.remove`/timeout behavior. N07 does not invent them. `users.banned_until` is still enforced by auth for out-of-band bans; `users.timeout_until` is display-only.
  - `PATCH /api/v1/users/@me` profile updates and `GET /api/v1/users/{user_id}` are still not implemented.
  - There is no audit-log read endpoint; audit writes are best-effort and do not fail the mutation.
  - Role mentions are not emitted: the pinned message schema has only user summaries. The `mentionable` flag is stored.
  - `PublishChannel` resolves each connected user's permission with a 2s timeout per user. Errors fail closed (event skipped). This is O(users) database work per message and needs batching or an audience cache at scale.
  - The resolver caches the global role list; an out-of-band database edit can leave it stale until the process restarts or a role API mutation invalidates it.
  - There is no rate limit specific to role CRUD beyond authentication.
  - Live sessions that already received an event cannot have it recalled after losing access; future events and replay are filtered.
  - Gateway sequences/resume remain in-memory; a restart rejects resume and resets streams.
- **Next task:** materialize `plans/08-attachments-reactions.md`, then start N08 task 1. N08 owns upload/download, attachment metadata, message attachments, reactions, and `reaction.*` gateway events.
- **Traps:**
  - Migration `0006_roles_permissions` seeds the fixed default role ID `role_01ARZ3NDEKTSV4RRFFQ69G5FAV`. Do not create a second `@everyone`; the partial unique index rejects it.
  - Role permissions are stored as decimal TEXT to preserve the full uint64 range. Use `strconv.FormatUint`/`ParseUint`; never scan them into a signed INTEGER.
  - `permissions.Set` and `store.Role.Permissions` are `uint64`. Unknown bits survive role JSON and effective sets; `All` is the implemented-bit mask for owner/administrator.
  - The resolver caches only the role list. Call `Invalidate` after every role mutation (the HTTP handler does this in `publishRoleEvent`). Member role IDs are queried per request, so `nest member role` changes apply without invalidation.
  - `requireChannelPermission` returns `fiber.ErrNotFound` for hidden channels and `fiber.ErrForbidden` for a missing bit. Do not write a response and return `nil` from a mid-handler helper; that lets the handler continue.
  - Hidden channels are filtered before pagination. `listChannels` uses `ListAllChannels` and computes `total` from visible rows; do not revert to `ListChannels` pagination without fixing totals.
  - `updateMessage`/`deleteMessage` check `VIEW_CHANNEL` first, then pass `MANAGE_MESSAGES` so authors can still edit their own messages.
  - `roleActor` falls back to `permissions.ForUser` only when `s.permissions == nil`. Production always wires the resolver; keep the fallback for minimal test harnesses.
  - Default role PATCH name/position and DELETE return `409 conflict`; permissions/color/hoist/mentionable are allowed.
  - Role create with an omitted position uses `MAX(position)+1` capped at 1000. Hierarchy checks happen after the position is known.
  - `Member.roles` excludes the implicit default role and is hydrated in list/get via `memberRoleIDsForUsers`; keep the nil-to-empty guard in `memberJSON`.
  - `PublishChannel` validates the channel ID and event name, marshals once, snapshots streams under the hub lock, resolves audiences outside the lock, then appends under the lock. Do not call the resolver while holding `h.mu`.
  - Channel-scoped `Event.ChannelID` is the replay filter key. `attach` takes the viewable set computed in `Serve`; `nil` means no authorizer (tests/legacy) and disables filtering.
  - If `ChannelAuthorizer.ViewableChannels` fails during `Serve`, the session closes `1011`. This is fail-closed; do not deliver unfiltered replay.
  - `publishRoleEvent` invalidates the resolver before publishing. Role events are nest-scoped and use `publishGateway`; message events must use `publishChannelEvent`.
  - Role list cursors use scope `roles`; member cursors use `members`; channel cursors use `channels[:room]`.
  - `optionalPermission` rejects JSON null, leading zeros, and values above uint64. The protocol treats permissions as a decimal string.
  - The HTTP test env wires both `Permissions` and `ChannelAuthorizer` to the same resolver. Gateway unit tests without an authorizer publish channel events to all streams.
  - `permissions.ForUser` is only the fallback; all production handlers call the resolver through `requirePermission`/`requireChannelPermission`.
  - The default role baseline is `"3"`. Changing its permissions affects every member immediately on the next request.
  - CLI role assignment validates `usr_`/`role_` prefixes and role existence, rejects the default role, and writes audit rows. It does not emit gateway events.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `./bin/nest member roles <user_id>`
  - `./bin/nest member role add <user_id> <role_id>`
  - `./bin/nest member role remove <user_id> <role_id>`
  - `./bin/nest invite create --expires 168h --max-uses 1`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Role/member/message endpoints require a bearer token; use the auth flow or HTTP tests.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N07 commits.
- **Open questions / protocol gaps:**
  - Role assignment needs a REST/gateway surface before CLI assignment can publish `member.update`.
  - Channel overwrite management needs a schema/endpoint. The resolver is ready for it.
  - Kick/ban/timeout and `member.remove` need protocol definitions, including member-list behavior and timeout enforcement.
  - Should role assignment or role CRUD be audited through a future audit API? The internal table is ready.
  - Role mentions need a payload/field in the pinned message schema; the server stores the `mentionable` flag but emits only user mentions.
  - `PATCH /users/@me` and `GET /users/{user_id}` are still unimplemented.
  - Should `PublishChannel` batch audience resolution or cache per-user role sets?
  - Read-state/unread and typing triggers remain missing.
  - Gateway sequence/resume persistence, trusted proxy config, and audit retention remain open.
  - Remaining earlier gaps: attachments/reactions N08, retention N09, voice N10, video N11, Lua N12.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; N07 is pushed to `origin/main` |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth`, `0003_rooms_channels`, `0004_messages`, `0005_invites_members`, `0006_roles_permissions` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit, open/invite/closed registration |
| Owner + permissions | first user owner; default `@everyone` role; resolver, hierarchy, overwrites |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap, hidden-channel filtering |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence, message/member/role dispatches, channel audience filtering |
| Messages | CRUD, nonce idempotency, slowmode, embeds, mentions, before/after/around, channel-scoped events |
| Invites | hashed codes, expiry, uses, revocation, CLI operator commands, invite-only registration |
| Members | list/get/nickname update, role hydration, join-time ordering, gateway add/update |
| Roles | default role, CRUD, hierarchy, pagination, gateway create/update/delete, operator assignment |
| Audit | internal `audit_log`; no HTTP surface |
| Moderation | kick/ban/timeout surface blocked by protocol; `banned_until` enforced in auth |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N07 run `48175237634` passed on `main` |
| Completed chunks | N01, N02, N03, N04, N05, N06, N07 (normative scope) |
| Next chunk file | `plans/08-attachments-reactions.md` not materialized |

## Session log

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
