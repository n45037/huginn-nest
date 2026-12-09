# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N10 voice signaling and SFU)

## Hand-off

- **Last session:** 2026-12-09 — completed N10 end to end.
- **Current chunk:** N10 — Voice signaling and SFU. **Status: complete.** Do not
  start N11 in this session.
- **Next chunk:** N11 — Video and screen share. `plans/11-video.md` is not
  materialized yet; materialize it from the master plan before coding. N10 left
  `self_video`/`self_stream`, `STREAM`, and the empty `video_codecs` carrier in
  place but forwards no video.
- **Build/test:** `make check` is green (go vet, golangci-lint with 0 issues,
  `go test ./...`, build). `go test -race ./...` is green. `make spec-check`
  passes against `1.0.0-rc.1` (99 golden, 94 invalid, 93 schemas, manifest
  verified). `git diff --check` is clean. `docker build -t huginn-nest:dev .`
  succeeds. A real-binary smoke test passed join/roster/update/moderation,
  bidirectional loopback Opus RTP through the embedded SFU, and leave.
- **What works:**
  - All N01–N09 behavior remains.
  - `internal/media` (new):
    - Pinned voice wire types: `VoiceState`, `Session`, `Roster`, `MediaPolicy`,
      `ICEServer`, join/update/moderation requests, `Speaking`, and the
      `VOICE_SIGNAL` `Signal`/`Candidate` shapes. `Signal.UnmarshalJSON`
      distinguishes an absent `candidate` from an explicit `null`.
    - Validation for session IDs, negotiation IDs, SDP size (256 KiB), candidate
      size (2048 bytes), signal types, and client-sent `error` frames.
    - In-memory one-session-per-user roster with join/rejoin/move/leave,
      self updates, moderation, capacity, channel-type checks, hidden-channel
      `404`, listen-only members, and `voice.state` publication.
    - TURN REST credentials (`username = <expiry>:<user_id>`,
      `credential = base64(HMAC-SHA1(secret, username))`), STUN/TURN advertise,
      `public_ip` rewrite, UDP range, and Opus policy.
    - Permission reconciler for live sessions and explicit `Run`/`Shutdown`.
    - `AttachConnection`/`DisconnectFamily` bind a session to the
      refresh-token family; unknown/expired IDs produce fatal in-band errors.
    - Embedded Pion v4 SFU (`sfu.go`): one PeerConnection per participant per
      channel, Opus-only media engine, BUNDLE/rtcp-mux defaults, ICE-TCP,
      perfect negotiation with the server as impolite peer, trickle ICE, ICE
      restart, per-publisher `TrackLocalStaticRTP` fan-out, mute/deafen at write
      time, speaking detection, per-session signal budget, and cleanup.
    - Headless Pion tests: offer/answer, audio both ways, multi-peer fan-out,
      server mute/deafen and self-deafen, ICE restart, invalid SDP/candidate,
      stale answer/candidate discard, unknown/expired sessions, negotiation
      conflict, rate limit/abuse, leave cleanup, speaking transitions, TURN
      secret hygiene, config validation.
  - `internal/gateway`:
    - `Voice` bridge interface; `AttachConnection` on IDENTIFY, detach and
      `DisconnectFamily` on connection close.
    - `media.v1` capability gate; malformed frames close `4000`; sustained
      abuse closes `4009`; runtime errors stay in-band.
    - Gateway-level outer frame budget; `VOICE_SIGNAL` consumes no sequence
      number and never enters the resume buffer. `Session.SendVoiceSignal`
      writes server-initiated offers, answers, candidates, and errors.
  - HTTP:
    - `GET/POST/PATCH/DELETE /api/v1/channels/{channel_id}/voice` and
      `PATCH /api/v1/channels/{channel_id}/voice/{user_id}` with the pinned
      shapes and status codes. POST accepts an optional JSON body; a body with a
      non-JSON content type is `415`; invalid JSON is `400`.
    - `features.media` and `features.voice` are true when the media subsystem is
      enabled; `features.video` stays false.
    - `[media]` TOML and `HUGINN_MEDIA_*` environment configuration with
      startup validation.
  - Runtime: media service, gateway bridge, HTTP routes, reconciler goroutine,
    and shutdown ordering are wired in `cmd/nest`. The gateway gets no voice
    bridge when media is disabled.
  - Docs: new `docs/voice.md`; updated gateway/architecture/security/deployment/
    README/PLAN, `nest.example.toml`, `.env.example`, and `compose.yaml`
    (UDP port range).
- **What is stubbed/broken:**
  - Video/screen share are N11. `self_video`/`self_stream` are state-only; no
    video track is forwarded.
  - Voice sessions are in memory and are not resumed. A restart, a fatal signal
    error, or a gateway family disconnect ends the session.
  - The v1 REST join cannot name one gateway connection. Sessions bind to the
    refresh-token family, so any connection in that family closing ends the
    session. This is a documented protocol limitation.
  - Metrics are still a recorded gap for N13. There is no promoter/collector
    for SFU packet, jitter, or loss counts; only lifecycle logs exist.
  - There is no admin API to kick a participant from voice, no per-user audio
    volume, no server-side jitter buffer, and no transcoding.
  - HTTP voice mutations are not behind a fixed-window rate limiter; signaling
    is rate-limited in the media/gateway layer.
  - The reconciler is periodic (`30s` default), so a permission loss can take up
    to one interval to end a session. There is no permission-change hook.
  - `VOICE_SIGNAL` candidate counts are bounded by the outer frame budget, not a
    separate per-negotiation count.
  - Earlier gaps remain: kick/ban/timeout, `member.remove`, role assignment over
    HTTP, user profile update/lookup, read states, typing, thumbnails, standalone
    reaction list, persisted gateway sequences, trusted-proxy config, audit
    retention.
- **Next task:** materialize `plans/11-video.md` from the master plan, then start
  N11 task 1. Do not add a second signaling shape; extend `VOICE_SIGNAL` and the
  `media.video_codecs` carrier defined in the pinned spec.
- **Traps:**
  - Migration order is `0001_init` … `0008_retention`. N10 adds no migration.
    Never edit an applied migration.
  - Keep `_txlock=immediate` in the SQLite DSN, the unconditional message-count
    triggers, and the retention/attachment worker shutdown ordering from N09.
  - Fiber route parameters may alias a reusable request buffer. `media.Join`
    clones `channelID` and `familyID` before storing them; do not remove those
    clones.
  - `media.Signal` has a custom `UnmarshalJSON` with an unexported
    `candidateSet`. An absent candidate and `candidate: null` are different: an
    ICE frame without a candidate property is malformed, an explicit null is
    end-of-candidates.
  - Pion's `OnNegotiationNeeded` is deliberately not wired. Server offers are
    triggered only by track set changes (`addSubscriberTrack`,
    `removeSubscriberTrack`, first answer sync). Wiring it back causes an offer
    loop.
  - `TrackLocalStaticRTP.WriteRTP` rewrites SSRC/payload type per binding; write
    the same packet to every subscriber and apply mute/deafen before writing.
  - The server is the impolite peer. A client offer while a server offer is
    outstanding returns `negotiation_conflict` and is ignored.
  - `media.Moderate` requires `MUTE_MEMBERS` for `server_mute` and
    `DEAFEN_MEMBERS` for `server_deaf`, plus strict hierarchy unless owner or
    `ADMINISTRATOR`. A request setting both bits needs both permissions.
  - `removeLocked` calls `sfu.removeParticipant` under `s.mu`; the SFU worker
    must never call back into the media service while that lock is held.
  - The gateway closes `VOICE_SIGNAL` with `4000` when no media service is wired;
    `cmd/nest` wires the bridge only when `mediaService.Enabled()`.
  - `featuresForBuild` takes an explicit `mediaEnabled` argument; do not restore
    the old zero-argument signature without updating the meta tests.
  - `cmd/nest` starts the media reconciler after the listener setup and calls
    `mediaService.Shutdown` after `gatewayHub.Shutdown`, before waiting for
    `mediaDone`.
  - `make spec-check` requires the sibling `../protocol` repository or
    `PROTOCOL_REPO`/`PROTOCOL_SNAPSHOT`. The pinned snapshot is `1.0.0-rc.1`.
  - Temporary smoke programs must be removed before committing. The N10 smoke
    lived under `smoke_tmp/` and is gone.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`
  - `go test ./internal/media/ -run 'TestSFU' -count=1 -v`
  - `go test ./internal/media/ -run 'TestSFUMultiPeerFanOut' -count=50`
  - `docker build -t huginn-nest:n10 .`
  - `docker compose up -d --build` (publishes 8080 and 50000–50100/udp)
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`
  - `curl -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/channels/$CHANNEL/voice`
- **Open questions / protocol gaps:**
  - The spec says a session is bound to one gateway connection, but the v1 REST
    join has no connection identifier. The family binding is the documented
    workaround; a future protocol version should add a connection/session
    binding if multi-connection users need independent voice sessions.
  - `voice.speaking` has no client-side activity input in v1; the server derives
    it from RTP arrival and a silence timer. The exact transition cadence is
    implementation-defined.
  - The spec recommends TURN for NATed nests but does not define credential
    refresh during a long session. The implementation reissues credentials only
    on join.
  - Metrics names are recommended but no endpoint exists; N13 should add
    Prometheus/OpenTelemetry.
  - Video and screen-share SDP details, RID/layer selection, and bandwidth
    hints remain N11.
  - Candidate-count limits and a per-negotiation budget are implementation
    choices not pinned by the schema.

## Session log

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
