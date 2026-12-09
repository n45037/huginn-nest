# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N13 hardening and release)

## Hand-off

- **Last session:** 2026-12-09 — completed N13 end to end.
- **Current chunk:** N13 — Hardening and release. **Status: complete.** This is
  the final nest chunk.
- **Next task:** tag and publish the release (`v1.0.0`), then run cross-repo
  compatibility tests in `huginn-client` and `huginn-flock` against this build.
  Any new wire feature starts in `huginn-protocol`; do not add one here.
- **Build/test:** `make check` is green (go vet, golangci-lint with 0 issues,
  `go test ./...`, build). `go test -race ./...` is green. `make spec-check`
  passes against `1.0.0-rc.1`. `git diff --check` is clean. The GoReleaser
  config validates and `goreleaser release --snapshot --clean` builds all six
  binaries and checksums. `docker build -t huginn-nest:n13 .` succeeds. A
  real-binary smoke test enabled the admin listener, scraped `/metrics`, opened
  pprof, confirmed the public listener returns 404 for `/metrics`, created a
  backup, restored it into a fresh directory, verified the same nest ID and
  `readyz`, and ran `nest db integrity` on both copies.
- **What works:**
  - All N01–N12 behavior remains.
  - Private admin listener (`[admin]`, `HUGINN_ADMIN_*`), disabled by default,
    separate from the public listener. `/metrics` and optional `/debug/pprof/*`
    are available; non-loopback binds require a token of at least 16 chars and
    tokens are compared in constant time. Public `/metrics` is 404.
  - Prometheus metrics: HTTP request count/duration/in-flight, Go/process
    collectors, `nest_build_info`, message/attachment/pending-deletion gauges,
    gateway sessions/online, Lua scripts/drops/runs/failures, and voice
    participants/channels/forwarded RTP packets.
  - Backup/restore: `nest backup <archive>` writes a 0600 tar.gz with a
    `VACUUM INTO` SQLite snapshot, both private keys, all attachments, and a
    versioned SHA-256 manifest. `nest restore <archive> --into <dir>` verifies
    every entry, rejects traversal/symlinks/duplicates, requires an empty target,
    extracts to a sibling temp dir, and renames into place.
  - `nest db status` compares applied and embedded migrations; `nest db
    integrity` runs `PRAGMA integrity_check` and `PRAGMA foreign_key_check`.
  - Security headers on every public response: nosniff, DENY framing,
    no-referrer, deny-all CSP, same-origin resource policy, restrictive
    permissions policy, and HSTS only for an HTTPS `public_url`. JSON bodies are
    capped at 1 MiB before binding.
  - Release: `.goreleaser.yaml` for linux/darwin/windows amd64/arm64 with
    version ldflags, archives, checksums, changelog, and snapshot support;
    tag-triggered `.github/workflows/release.yml` runs `make check`, publishes
    release artifacts, and pushes multi-arch GHCR images. CI validates the
    GoReleaser config.
  - Docs: new `docs/operations.md`, `docs/upgrade.md`, `docs/compatibility.md`,
    `CHANGELOG.md`; updated README, architecture, security, deployment, PLAN,
    example config, and `.env.example`.
- **What is stubbed/broken:**
  - No tag or GitHub release has been published from this machine; the final
    `v1.0.0` tag/release is an operator action.
  - Metrics cover lifecycle and packet counts, not RTP jitter, loss, REMB,
    selected layer, or per-script latency. These remain a N13+ observability
    gap; no alerting rules ship in the repo.
  - pprof is adapted through `httptest`, so long CPU/trace profiles are buffered
    rather than streamed. Use short profiles or attach a debugger for long runs.
  - There is no distributed tracing, no OpenTelemetry, and no metrics
    persistence.
  - Backups do not include `nest.toml`, reverse-proxy config, or TURN secrets;
    restore those separately. Archives are not encrypted by the nest.
  - No downgrade path after migrations; restore a backup instead.
  - The release workflow publishes to GHCR and GitHub Releases, but has not been
    executed on CI from this session.
  - Earlier gaps remain: kick/ban/timeout, `member.remove`, role assignment over
    HTTP, user profile update/lookup, read states, typing, thumbnails, standalone
    reaction list, persisted gateway sequences, trusted-proxy config, audit
    retention, TURN credential refresh, Lua instruction accounting/UTF-8, and a
    Lua/command wire surface.
- **Traps:**
  - Migration order is `0001_init` … `0009_lua`. N13 adds no migration. Never
    edit an applied migration.
  - The admin listener is deliberately separate. Do not mount `/metrics` or
    `/debug/pprof` on the public app.
  - `admin.host` non-loopback without a token is a config error. Keep it that
    way; the token is never logged.
  - HTTP metrics use `c.Route().Path` for cardinality. Never label by raw path or
    request ID.
  - `limitJSONBody` only inspects `application/json`; multipart uploads use the
    global Fiber limit and the attachment validators. Keep both paths.
  - Security headers are installed before request ID/logging/spec-version
    middleware so early errors still carry them.
  - Backups include `nest_ed25519.key` and `auth_ed25519.key`; the archive is a
    secret. `Create` requires the nest key; auth key is included when present.
  - `VACUUM INTO` is used for consistency. Do not replace it with a file copy of
    a live database.
  - Archive entries are allowlisted (`manifest.json`, `nest.db`, both key names,
    `attachments/<valid-key>`); restore re-verifies hashes and rejects
    traversal/symlinks/duplicates. Do not relax this.
  - `nest restore` accepts the archive before or after `--into` only because of
    the manual pre-parse; Go's `flag` stops at the first positional.
  - GoReleaser runs `go mod tidy`; do not let it rewrite unrelated dependency
    blocks. Keep `dist/` gitignored.
  - Dockerfile version labels require `ARG VERSION` in the final stage; the
    build stage ARG does not carry over.
  - Keep `_txlock=immediate`, the unconditional message-count triggers, and the
    retention/attachment/Lua worker shutdown ordering.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`
  - `make release-snapshot` (requires GoReleaser v2)
  - `docker build -t huginn-nest:n13 .`
  - `HUGINN_ADMIN_ENABLED=true HUGINN_ADMIN_PORT=9090 go run ./cmd/nest serve`
  - `curl -fsS http://127.0.0.1:9090/metrics`
  - `nest backup /secure/backups/nest.tar.gz`
  - `nest restore /secure/backups/nest.tar.gz --into /srv/huginn/data`
  - `nest db status`, `nest db integrity`
  - `git tag v1.0.0 && git push origin v1.0.0` (operator action; triggers release)
- **Open questions / protocol gaps:**
  - The pinned contract still has no Lua admin/command surface, member-remove
    flow, kick/ban/timeout, role assignment, read states, or typing. Those start
    in `huginn-protocol` if they are still wanted.
  - Release signing (cosign/minisign) and SBOM generation are not configured;
    checksums are provided.
  - The admin listener is HTTP by default. If it is exposed beyond loopback, put
    it behind a private TLS proxy or a service mesh; the token is not a
    substitute for transport encryption.
  - Cross-repo compatibility (client/flock) is not exercised in this repository;
    it needs a disposable nest and the other repos' test harnesses.
  - The project has no published release yet; the tag is the next step.

## Session log

### 2026-12-09 — N13 hardening and release
- Materialized `plans/13-hardening-release.md`.
- Added `internal/metrics` and the private `internal/admin` listener with
  bearer auth, Prometheus text exposition, optional pprof, and `[admin]` config.
- Added HTTP request metrics, component stats (store/gateway/Lua/media), and
  forwarded RTP packet counters.
- Added `internal/backup` with verified archives, `nest backup`/`restore`,
  `nest db status`/`integrity`, and store maintenance helpers.
- Added public security headers, HSTS gating, a 1 MiB JSON body limit, and
  regression tests.
- Added GoReleaser config, the tag-triggered release workflow with multi-arch
  GHCR images, `CHANGELOG.md`, `docs/compatibility.md`, `docs/upgrade.md`, and
  `docs/operations.md`.
- Verified `make check`, race tests, `make spec-check`, `git diff --check`, the
  GoReleaser snapshot, Docker build, and real-binary admin/metrics and
  backup/restore/integrity smoke tests.
- Commits: `6ca407c` chunk, `abde403` metrics/admin, `bfc7771`
  backup/restore/integrity, `f91a7c2` security headers, `2447af6` release
  workflow, `d0a466c` docs/hand-off, `161f3f4` backup migration fix.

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
