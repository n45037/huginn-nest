# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N12 Lua runtime)

## Hand-off

- **Last session:** 2026-12-09 — completed N12 end to end.
- **Current chunk:** N12 — Lua runtime. **Status: complete.** Do not start N13 in
  this session.
- **Next chunk:** N13 — Hardening and release. `plans/13-hardening-release.md` is
  not materialized yet; materialize it from the master plan before coding. N13
  owns metrics, backup/restore, integrity checks, security review, and release
  packaging. The Lua gaps below are v1 scope, not N12 leftovers.
- **Build/test:** `make check` is green (go vet, golangci-lint with 0 issues,
  `go test ./...`, build). `go test -race ./...` is green. `make spec-check`
  passes against `1.0.0-rc.1`. `git diff --check` is clean.
  `docker build -t huginn-nest:n12 .` succeeds, and a container run with
  `HUGINN_LUA_ENABLED=true` reports ready and advertises `features.lua=true`. A
  real-binary smoke test registered an owner, installed and enabled a script,
  observed `on_message` and `on_command` replies, read logs, disabled the
  script, and confirmed no further replies.
- **What works:**
  - All N01–N11 behavior remains.
  - Optional `[lua]` config (`enabled`, `timeout_ms`, `memory_mb`), environment
    overrides, validation, and `features.lua` in the well-known and nest-info
    documents. Default is disabled.
  - Migration `0009_lua`: scripts, per-script storage, per-script logs, and the
    `lua.revision` settings counter. Script and log IDs use `scr_`/`lgl_`.
  - Operator lifecycle: `nest lua add` (validates/compiles in a dry-run
    sandbox, discovers hooks and commands), `list`, `enable`, `disable`,
    `logs`, and `remove`. `--owner` defaults to the first owner account.
  - Sandbox: one short-lived `nest lua-worker` child per invocation with an
    empty environment; base/table/string/math only; `os`, `io`, `package`,
    `debug`, `coroutine`, `channel`, `require`, `dofile`, `loadfile`, `load`,
    `loadstring`, `getfenv`, `setfenv`, `collectgarbage`, `module`, and
    `newproxy` are absent. `print` becomes an info log.
  - Limits: 500 ms default wall clock, 32 MiB default heap watchdog (child exit
    code 3), 50 host calls, 100 logs, 64 KiB storage per script (8 KiB per
    value), 256 KiB source, 64 scripts, 8 scripts per event, 256-event queue,
    60 script messages per minute per script.
  - `huginn` module: `send_message`, `reply`, `get_member`, `register_command`,
    `storage_get`, `storage_set`, and `log`. Host calls are JSON-line RPC and
    are re-checked in the parent.
  - Hooks: `on_message`, `on_command`, `on_member_join`, `on_member_leave`
    (reserved), and `on_voice_state`. Message and voice hooks require the script
    owner's live `VIEW_CHANNEL`; script messages require the owner's live
    `SEND_MESSAGES` and are authored by the owner.
  - Live reload: every lifecycle change bumps `lua.revision`; the running nest
    checks it before each event and rebuilds scripts/commands without a restart.
  - Script messages publish ordinary `message.create` dispatches and notify
    retention. They do not re-enter Lua hooks.
  - Docs: new `docs/lua.md`; updated README, architecture, security, deployment,
    PLAN, example config, and `.env.example`.
- **What is stubbed/broken:**
  - The pinned protocol has no Lua admin API, script schema, or command
    discovery. Lifecycle is CLI-only and commands cannot be discovered by
    clients; `on_command` is parsed from `!name args` message text.
  - gopher-lua v1.1.2 has no instruction-count hook and no `utf8` library.
    Wall-clock plus memory limits replace the instruction budget; `utf8` is not
    available to scripts.
  - `on_member_leave` has no producer because the nest has no member-leave or
    `member.remove` flow. The hook and runtime API are wired for the future.
  - The memory watchdog samples heap usage every 25 ms; a very fast allocation
    can reach the OS limit before the sample. The child boundary protects the
    nest, not the child itself.
  - No sandbox pool: every hook invocation starts a process. Lua is opt-in and
    the queue drops events when full.
  - Scripts cannot send embeds or attachments; only text.
  - Earlier gaps remain: kick/ban/timeout, `member.remove`, role assignment over
    HTTP, user profile update/lookup, read states, typing, thumbnails,
    standalone reaction list, persisted gateway sequences, trusted-proxy
    config, audit retention, and TURN credential refresh during a long session.
- **Next task:** materialize `plans/13-hardening-release.md` from the master plan,
  then start N13 task 1. Do not add a Lua wire surface in N13; the pinned v1
  contract does not define one.
- **Traps:**
  - Migration order is `0001_init` … `0009_lua`. Never edit an applied
    migration.
  - Keep `_txlock=immediate` in the SQLite DSN, the unconditional message-count
    triggers, and the retention/attachment/Lua worker shutdown ordering.
  - The sandbox worker mode is selected by `HUGINN_LUA_WORKER=1` or the hidden
    `nest lua-worker` argument before config/DB initialization. Do not move that
    check after configuration loading.
  - The child environment is deliberately empty. Do not inherit `HUGINN_*`
    secrets into the runner.
  - Memory-limit failures are child exit code 3. Do not emit an `error` message
    before exiting or the parent will classify it as a script error instead of
    `ErrLimit`.
  - Child stdout is a JSON-lines protocol. All writes go through the mutexed
    emitter; a stray `print`/`os.Stdout` write corrupts the protocol. `print` is
    already redirected to logs.
  - Storage accounting counts key+value bytes. Replacement subtracts the old
    value but not the key; a new key adds both. Keep the child and parent quota
    math in sync.
  - Command registration in load mode must write to the replacement registry
    (`commandSink`), not the live one. Registering in the live map during reload
    leaves stale commands.
  - Script messages must not call `NotifyMessage`; they would recursively run
    hooks. The host path publishes only.
  - `featuresForBuild` now takes `(mediaEnabled, videoEnabled, luaEnabled)`;
    update tests when changing the signature.
  - HTTP depends on the `LuaNotifier` interface, not `*lua.Runtime`; keep the
    fake in `auth_handlers_test.go` in sync with new methods.
  - Media events are fan out through `voiceEventPublisher` in `cmd/nest/lua.go`;
    `media.Service.SetPublisher` should receive that wrapper, not the raw hub.
  - `nest lua logs` accepts the script reference before or after `--limit`
    (`logs echo --limit 10` and `logs --limit 10 echo` both work). Keep the
    manual pre-parse.
  - Sandbox tests re-execute the test binary through `TestMain` and the
    `HUGINN_LUA_WORKER=1` environment. A package that adds sandbox integration
    tests needs the same `TestMain` shape.
  - Temporary smoke programs must be removed before committing. The N12 smoke
    lived under `smoke_tmp/` and is gone.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`
  - `go test ./internal/lua/ -count=1 -v`
  - `go test ./cmd/nest/ -count=1 -v`
  - `HUGINN_LUA_ENABLED=true HUGINN_DATA_DIR=./data go run ./cmd/nest serve`
  - `nest lua add --name echo --file echo.lua --capabilities messages.read,messages.send --enable`
  - `nest lua logs --limit 20 echo`, `nest lua disable echo`
  - `curl -fsS localhost:8080/.well-known/huginn` and check `features.lua`
  - `docker build -t huginn-nest:n12 .`
- **Open questions / protocol gaps:**
  - A future protocol version could add script admin, command discovery, and
    hook configuration. Any such change starts in `huginn-protocol` and must be
    capability-gated and additive.
  - The v1 contract has no member-leave event producer; `on_member_leave` stays
    reserved until that flow exists.
  - Instruction accounting, a persistent sandbox worker pool, per-script CPU
    budgets, and a UTF-8 library are implementation choices for a later pass.
  - Scripts are single-owner; there is no shared/bot identity or per-script
    avatar. Messages show the owner's profile.
  - The spec says a session is bound to one gateway connection, but the v1 REST
    join has no connection identifier. The family binding remains the documented
    workaround.
  - Metrics names are recommended but no endpoint exists; N13 should add
    Prometheus/OpenTelemetry for Lua runs, failures, limits, queue drops, and
    latency.

## Session log

### 2026-12-09 — N12 Lua runtime
- Materialized `plans/12-lua.md`, recorded the missing Lua protocol surface, and
  kept lifecycle on the operator CLI.
- Added migration `0009_lua`, store CRUD/storage/logs/revision, `[lua]` config,
  capability/hook types, and validation helpers.
- Added the disposable child-process sandbox, JSON-lines job/RPC protocol,
  wall-clock and heap limits, forbidden-API stripping, and timeout/memory
  security tests.
- Added the runtime: revision reload, bounded event queue, hook fan-out,
  channel-visibility checks, command registry/conflict handling, storage quota,
  logs, and parent-side capability enforcement.
- Added the `huginn` module, operator `nest lua` lifecycle, host message/member
  adapters, voice event fan-out, `features.lua`, and startup/shutdown wiring.
- Added HTTP message/member notification tests, host permission/ban/rate tests,
  hidden-channel tests, docs/lua.md, and updates to README/architecture/security/
  deployment/PLAN/example config.
- Verified `make check`, race tests, `make spec-check`, `git diff --check`, a
  Docker build/run with `features.lua`, and a real-binary
  install/enable/reply/log/disable smoke test.
- Commits: `28f69c9` chunk, `6d5378b` schema/store/config/types, `3221ed6`
  sandbox, `0a9dedf` runtime/host/CLI, `709588b` tests/docs, `fa45800`
  dry-run/timeout hardening.

### 2026-12-09 — N11 video and screen share
- Materialized `plans/11-video.md` and recorded the v1 subscription/source
  metadata gaps before coding.
- Added `[media].video_enabled`, `HUGINN_MEDIA_VIDEO_ENABLED`, VP8/VP9 policy and
  media-engine registration, `features.video`, and SDP classification for
  audio+video offers.
- Added SFU video receive/forwarding: camera and screen sources, simulcast
  grouping by mid, per-subscriber outgoing tracks, layer selection, sequence and
  timestamp rewriting, and cleanup on leave/source removal.
- Added REMB-driven layer selection with hysteresis, per-subscriber independence,
  PLI/FIR keyframe translation, and rate-limited keyframe requests.
- Added live `STREAM` enforcement at packet time, state clearing on permission
  loss, resume on regain, and video independence from audio mute/deafen.
- Added headless camera, screen, simulcast, late-subscriber, multi-publisher,
  permission, continuity, and shutdown tests.
- Added `docs/video.md`; updated voice/architecture/security/deployment/README/
  PLAN and the example config.
- Verified `make check`, `go test -race ./...`, `make spec-check`,
  `git diff --check`, Docker build `huginn-nest:n11`, and a real-binary video
  REST smoke test plus the video-disabled feature flag.
- Commits: `9cd2782` chunk, `78d430a` policy/features, `d5d5649` forwarding,
  `13ad1eb` layer selection, `00765d3` STREAM enforcement, plus the docs and
  verification commit.

### 2026-12-09 — N10 voice signaling and SFU
- Materialized `plans/10-voice.md`, pinned `github.com/pion/webrtc/v4@v4.2.29`,
  and recorded the protocol decisions/gaps before coding.
- Added `internal/media` wire types, validation, the in-memory voice service with
  REST semantics, moderation hierarchy, TURN credentials, and event publication.
- Added the embedded Pion v4 SFU: Opus-only media engine, BUNDLE/rtcp-mux,
  trickle ICE, perfect negotiation, ICE restart, RTP fan-out, mute/deafen at
  write time, speaking detection, signal budgets, and cleanup.
- Added the gateway `VOICE_SIGNAL` bridge with capability gating, malformed/abuse
  close codes, family attach/detach, and no sequence consumption.
- Added the voice HTTP routes, optional join body, feature flags, `[media]`
  TOML/env configuration, reconciler, and `cmd/nest` wiring/shutdown.
- Added media/gateway/HTTP/config tests, `docs/voice.md`, and updates to
  gateway/architecture/security/deployment/README/PLAN, example config, and
  compose UDP ports.
- Verified `make check`, `go test -race ./...`, `make spec-check`,
  `git diff --check`, Docker build, and a real-binary smoke test covering REST
  join/roster/update/moderation, bidirectional loopback RTP, and leave.
- Commits: `d68383e` chunk/Pion pin, `3e2c36a` state/service, `08857b9` SFU,
  `a710b2b` gateway signaling, `b0a131f` HTTP/runtime wiring, plus the docs and
  verification commit.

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
  `26889d8` HTTP/runtime wiring, `2f7f18f` batch-clamp fix, `62f4a3c`
  docs/hand-off.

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
