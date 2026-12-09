# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N11 video and screen share)

## Hand-off

- **Last session:** 2026-12-09 — completed N11 end to end.
- **Current chunk:** N11 — Video and screen share. **Status: complete.** Do not
  start N12 in this session.
- **Next chunk:** N12 — Lua runtime. `plans/12-lua.md` is not materialized yet;
  materialize it from the master plan before coding. N11 left the media path
  complete for VP8/VP9 camera and screen sources; N12 is independent of media.
- **Build/test:** `make check` is green (go vet, golangci-lint with 0 issues,
  `go test ./...`, build). `go test -race ./...` is green. `make spec-check`
  passes against `1.0.0-rc.1` (99 golden, 94 invalid, 93 schemas, manifest
  verified). `git diff --check` is clean. `docker build -t huginn-nest:n11 .`
  succeeds. A real-binary smoke test passed feature flags, VP8/VP9 policy,
  `self_video`/`self_stream`, roster, and leave; a second run verified that
  `video_enabled=false` advertises `features.video=false` while media/voice stay
  true.
- **What works:**
  - All N01–N10 behavior remains.
  - Video configuration: `[media].video_enabled` and
    `HUGINN_MEDIA_VIDEO_ENABLED`, default `true`. When media is on and video is
    on, `features.video` is true and `media.video_codecs` is `["vp8","vp9"]`;
    turning video off advertises `[]` and marks the flag false.
  - Pion media engine: VP8 and VP9 with standard payload types, RTX, and
    `goog-remb`/`nack`/`nack pli`/`ccm fir` feedback. H.264 is not advertised.
  - SDP classification accepts audio+VP8/VP9 offers, rejects video-only or
    unsupported-video offers with non-fatal `unsupported_media`, and keeps
    audio working when a video section is unusable.
  - `internal/media` SFU video path:
    - Receives camera, screen-share, and simulcast video from valid VP8/VP9
      tracks. Simulcast layers are grouped by transceiver `mid`; a separate
      m-line is a separate source.
    - Creates one outgoing `TrackLocalStaticRTP` per publisher source per
      subscriber, negotiates it like audio, and attaches existing sources to
      late subscribers.
    - Forwards one selected layer per subscriber. Sequence numbers are rewritten
      per subscriber; timestamps stay continuous across a layer switch and
      same-frame packets keep equal timestamps. Incoming header extensions are
      dropped and the outgoing sender interceptors add the negotiated
      congestion-control extension.
    - Layer selection defaults to the highest layer. REMB from a subscriber's
      video sender lowers or raises the target layer with hysteresis
      (`<350k -> q`, `<1M -> h`, otherwise `f`; upgrades need 420k/1.2M). The
      selection is per subscriber and per source.
    - Keyframe requests: PLI/FIR from a subscriber is translated to a
      rate-limited PLI for the publisher's selected layer; a layer switch also
      requests a keyframe. Requests are limited to one per source per second.
    - `STREAM` is checked at packet time. A publisher without it has video
      drained and never forwarded; losing it stops video immediately, clears
      `self_video`/`self_stream`, and emits one `voice.state`; regaining it
      resumes forwarding without a rejoin.
    - Audio mute/deafen do not affect video: self-deaf, server-deaf, and
      server-muted participants still receive or publish video.
    - Leave, move, family disconnect, reconciler end, and shutdown remove all
      subscriber tracks and close the participant.
  - Tests (headless Pion, loopback):
    - Camera forwarding, separate screen-share source, late subscriber,
      simulcast layer existence, default highest layer, REMB down/up switch,
      per-subscriber independence, two-publisher fan-out, sequence/timestamp
      continuity, hysteresis, PLI rate limiting, `STREAM` gating, live
      permission loss/regain, state clearing, mute/deafen independence, leave,
      and shutdown cleanup.
  - Docs: new `docs/video.md`; updated `docs/voice.md`, architecture, security,
    deployment, README, PLAN, `nest.example.toml`, and `.env.example`.
- **What is stubbed/broken:**
  - v1 has no client subscription message, layer preference, or bandwidth hint
    in `VOICE_SIGNAL`. Layer selection is server-side and REMB-driven only.
  - v1 has no per-track source metadata. Camera and screen share are separate
    forwarded sources but cannot be labeled as such in `voice.state`.
  - There is no layer-liveness timeout. If a publisher stops sending one
    simulcast layer without renegotiating, the last-known layer set remains.
  - H.264 is not advertised in this build.
  - Video/audio metrics (packets, jitter, loss, selected layer) remain a gap for
    N13; only lifecycle/failure logs exist.
  - Earlier gaps remain: kick/ban/timeout, `member.remove`, role assignment over
    HTTP, user profile update/lookup, read states, typing, thumbnails, standalone
    reaction list, persisted gateway sequences, trusted-proxy config, audit
    retention, and TURN credential refresh during a long session.
- **Next task:** materialize `plans/12-lua.md` from the master plan, then start
  N12 task 1. Do not add video wire fields or a subscription opcode; the pinned
  v1 contract does not define them.
- **Traps:**
  - Migration order is `0001_init` … `0008_retention`. N11 adds no migration.
    Never edit an applied migration.
  - Keep `_txlock=immediate` in the SQLite DSN, the unconditional message-count
    triggers, and the retention/attachment worker shutdown ordering from N09.
  - Fiber route parameters may alias a reusable request buffer. `media.Join`
    clones `channelID` and `familyID` before storing them; do not remove those
    clones.
  - `media.Signal` has a custom `UnmarshalJSON` with an unexported
    `candidateSet`. An absent candidate and `candidate: null` are different.
  - Pion's `OnNegotiationNeeded` is deliberately not wired. Server offers are
    triggered only by track set changes (`addSubscriberTrack`,
    `addSubscriberVideoTrack`, `removePublisherTracks`, first answer sync).
    Wiring it back causes an offer loop.
  - `TrackLocalStaticRTP.WriteRTP` rewrites SSRC/payload type per binding; write
    the same audio packet to every subscriber and apply mute/deafen before
    writing. Video packets are rewritten per subscriber instead.
  - The server is the impolite peer. A client offer while a server offer is
    outstanding returns `negotiation_conflict` and is ignored.
  - `media.Moderate` requires `MUTE_MEMBERS` for `server_mute` and
    `DEAFEN_MEMBERS` for `server_deaf`, plus strict hierarchy unless owner or
    `ADMINISTRATOR`.
  - `removeLocked` calls `sfu.removeParticipant` under `s.mu`; the SFU worker
    must never call back into the media service while that lock is held.
  - Outgoing track keys are `a:<publisher>` for audio and
    `v:<publisher>:<source>` for video. Do not return to bare publisher IDs, or
    audio and video removal will collide.
  - `videoSourceKey` groups by transceiver `mid`. Do not group by RID; simulcast
    layers share an m-line, while camera and screen share have different mids.
  - `videoMaxRank` has intentional upgrade hysteresis (420 kbps and 1.2 Mbps).
    Changing a threshold without updating the REMB test will fail
    `TestVideoMaxRankHysteresis` and `TestSFUVideoSimulcastLayerSelection`.
  - Video test peers must attach both MID and RID RTP header extensions for
    simulcast. Without both, Pion logs `incoming SSRC failed Simulcast probing`
    and never fires `OnTrack`.
  - REMB must use the outgoing video track's SSRC as `SenderSSRC` for Pion to
    route it to the sender's RTCP reader. A random sender SSRC is dropped as
    unhandled.
  - `streamAllowed` is both a service field and an SFU atomic flag. Update it in
    `participantFlags`, `updateSFUFlagsLocked`, and `setStreamAllowed`; missing
    one leaves video forwarding on after permission loss.
  - `featuresForBuild` takes explicit `(mediaEnabled, videoEnabled)` arguments;
    update tests when changing the signature.
  - `classifyOfferSDP` is now a method on `sfu` because it depends on
    `videoEnabled`; do not make it a package function again without passing the
    flag.
  - `make spec-check` requires the sibling `../protocol` repository or
    `PROTOCOL_REPO`/`PROTOCOL_SNAPSHOT`. The pinned snapshot is
    `1.0.0-rc.1`.
  - Temporary smoke programs must be removed before committing. The N11 smoke
    lived under `smoke_tmp/` and is gone.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`
  - `go test ./internal/media/ -run 'TestSFUVideo|TestRewriteVideoHeader|TestVideo' -count=1 -v`
  - `go test ./internal/media/ -run 'TestSFUVideoMultiPeerMixedPublishers' -count=20`
  - `go test -race ./internal/media/ -count=1`
  - `docker build -t huginn-nest:n11 .`
  - `docker compose up -d --build` (publishes 8080 and 50000–50100/udp)
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`
  - `curl -fsS localhost:8080/.well-known/huginn` and check `features.video`
- **Open questions / protocol gaps:**
  - v1 has no subscription or layer-preference message. A future protocol
    version could add one, but it must be capability-gated and additive.
  - v1 has no per-track source metadata. A `source` field on `VoiceState` or a
    track descriptor would be a protocol change, not a nest-only change.
  - Layer liveness and an explicit "no video" state are implementation choices
    not pinned by the schema.
  - The spec says a session is bound to one gateway connection, but the v1 REST
    join has no connection identifier. The family binding remains the documented
    workaround.
  - `voice.speaking` still has no client activity input; the server derives it
    from audio RTP arrival and a silence timer.
  - TURN credential refresh during a long session is not defined; credentials are
    reissued only on join.
  - Metrics names are recommended but no endpoint exists; N13 should add
    Prometheus/OpenTelemetry for SFU packet, jitter, loss, and selected-layer
    counts.

## Session log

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
