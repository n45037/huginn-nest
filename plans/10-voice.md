# N10 — Voice signaling and SFU

Status: in progress
Goal: add in-memory voice sessions, the pinned REST join/roster/update/leave and
moderation surface, an embedded Pion v4 SFU that forwards Opus RTP without
transcoding, gateway `VOICE_SIGNAL` signaling, `voice.state` and
`voice.speaking` dispatches, ICE/TURN configuration, and a headless multi-peer
test.
Prerequisites: N09 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/media.md`, `spec/docs/adr/0009-media-signaling.md`,
`spec/docs/gateway.md` section 8, `spec/docs/errors.md` sections 5 and 6,
`spec/docs/events.md` section 12, `spec/docs/permissions.md`,
`spec/schemas/nest/voice-*.yaml`, `spec/schemas/nest/ice-server.yaml`,
`spec/schemas/gateway/voice-signal.yaml`,
`spec/schemas/gateway/events/voice-state.yaml`,
`spec/schemas/gateway/events/voice-speaking.yaml`, and the Voice operations in
`spec/openapi/nest.v1.yaml`.

## Protocol decisions and gaps recorded before coding

- There is no `VOICE_STATE` gateway opcode in v1. Join, update, leave, and
  moderation are REST mutations; the server fans out `voice.state`. SDP and
  trickle ICE travel in `VOICE_SIGNAL`, which is not a dispatch, consumes no
  sequence number, and is never replayed by resume.
- The client is the polite peer and the server is impolite. The server sets
  `polite: true` in every `VoiceSession`. A client offer that arrives while the
  server has an outstanding offer gets a non-fatal `negotiation_conflict`; the
  server ignores it.
- Voice sessions are in-memory. There is no migration: a restart ends every
  session, which matches the contract. The verifier and tests must not assume a
  `voice_sessions` table.
- A voice session is bound to the authenticated user and the refresh-token
  family of the gateway connection. The v1 wire contract has no way for a REST
  join to name an individual gateway connection, and a user may have multiple
  gateway connections in one family; the implementation treats the family as
  the binding and ends matching sessions when that family's gateway connection
  closes. This limitation is documented rather than hidden.
- Voice is gated by the `media` and `voice` feature flags. N10 advertises both
  when the media subsystem is enabled. `video` stays false and `video_codecs`
  is empty; the `self_video`/`self_stream` flags and `STREAM` permission are
  carried in state for N11 but no video track is forwarded in N10.
- Media policy: Opus only, 48 kHz, mono or stereo, 20 ms default frame duration,
  64 kbps default maximum bitrate, FEC enabled, DTX enabled, 50 participants by
  default. Values are configurable within the schema bounds.
- ICE: host candidates are always gathered. `public_ip` sets a 1:1 NAT mapping
  for host candidates; `udp_port_min`/`udp_port_max` constrain the UDP relay
  range. STUN URLs are operator-configured. TURN uses coturn-compatible
  ephemeral credentials (`username = <expiry>:<user_id>`,
  `credential = base64(HMAC-SHA1(turn_secret, username))`) so credentials are
  per-session and never logged or placed in dispatches. A TURN URL without a
  secret is a configuration error.
- `VOICE_SIGNAL` frames are validated against the pinned schema before touching
  Pion. A shape violation closes the gateway with `4000`; a runtime SDP or
  candidate failure produces an in-band error with the documented `fatal` flag.
  Per-session signal rate limits produce non-fatal `rate_limited`; sustained
  abuse closes with `4009`.
- `voice.speaking` has no client input in v1. The SFU derives it from RTP
  arrival and a short silence timer. It is advisory and rate-limited.
- Permission changes apply to live sessions through a periodic reconciler
  because the nest has no permission-change hook. Losing `VIEW_CHANNEL` or
  `CONNECT` ends the session; losing `SPEAK` or `STREAM` clears forwarding or
  the corresponding flags and emits `voice.state`.
- The SFU stays behind the `internal/media` package interface. There is no
  separate media process in v1.
- Server mute stops forwarding the target's audio to others; server deaf stops
  sending other participants' audio to the target. Self-deaf also stops
  forwarding to that participant. Flags never remove the member from the
  roster and never invalidate the session.
- Metrics are not implemented in N10; the contract's metric names remain a
  recorded gap for N13. The SFU logs session lifecycle and forwarding failures
  without logging SDP, ICE, TURN credentials, or IP addresses.

## Tasks (5)

- [x] **Task 1 — Voice state model, service, and REST semantics.**
  - `internal/media`: pinned request/response types (`VoiceState`, `Roster`,
    `Session`, `MediaPolicy`, `ICEServer`, join/update/moderation requests),
    validation, in-memory session/channel/roster state, join/rejoin/move/leave,
    self updates, moderator updates, and `voice.state` publication.
  - Authorization checks: `VIEW_CHANNEL`, `CONNECT`, `SPEAK`, `STREAM`,
    `MUTE_MEMBERS`, `DEAFEN_MEMBERS`; hidden channels look absent; text channels
    are `400 invalid_request`; capacity/disabled are
    `503 voice_unavailable` with `reason`; wrong active session is
    `409 conflict`.
  - Role-hierarchy checks for moderation (strictly outrank unless owner or
    `ADMINISTRATOR`); server mute/deafen state and effective forwarding flags.
  - Tests: defaults, rejoin/move, move invalidates the old session, roster
    order, flags, capacity, disabled mode, text channel, moderation hierarchy,
    session conflicts, event publication, publish failure does not fail the
    mutation, and no ICE/TURN secrets in state or roster.

- [x] **Task 2 — Pion v4 SFU, RTP forwarding, and signaling.**
  - One PeerConnection per participant per voice channel with an Opus-only
    media engine, BUNDLE/rtcp-mux defaults, configurable UDP port range and
    public IP, ICE-TCP fallback, and host/STUN/TURN configuration.
  - Perfect-negotiation loop: client offer → answer; server offer when the
    remote track set changes; answers matched by `negotiation_id`; trickle ICE
    both ways; stale candidates discarded; `negotiation_conflict` while an
    offer is outstanding; ICE restart with a new offer works without ending the
    session.
  - Forward each publisher's Opus RTP to every other participant through
    per-subscriber `TrackLocalStaticRTP`; apply server mute/deafen and
    self-deafen at write time; renegotiate on subscribe/unsubscribe; close and
    clean up on leave/disconnect.
  - Speaking detection from RTP arrival plus a silence timer, emitted as
    `voice.speaking` through the channel audience.
  - Per-session signal rate limiter: non-fatal `rate_limited`, sustained abuse
    closes with `4009`; validate SDP/candidate sizes and map Pion failures to
    the pinned `VOICE_SIGNAL` error catalog.
  - Tests with real headless Pion peers on loopback: offer/answer, trickle ICE,
    audio forwarding between peers, mute/deaf behavior, ICE restart, invalid
    SDP/candidate, stale negotiation, and multi-peer fan-out.

- [x] **Task 3 — Gateway `VOICE_SIGNAL` integration.**
  - Add a gateway voice interface: bind the authenticated session to the media
    service on IDENTIFY, detach on disconnect, route client signals, and send
    server-initiated offers/answers/candidates/errors.
  - Require the `media.v1` capability for `VOICE_SIGNAL`; otherwise close with
    `4000`. Keep the existing behavior when no voice service is configured.
  - Apply `4009` for signal abuse and `4000` for malformed frames; signal errors
    stay in-band and never consume a sequence number or enter the resume buffer.
  - End voice sessions when the bound gateway connection closes and emit
    `voice.state` with a null `channel_id`.
  - Tests: attach/detach, capability gate, offer answer round-trip, server
    offer/candidate delivery, malformed frame close, abusive close, and
    no sequence consumption.

- [ ] **Task 4 — HTTP voice API, permissions, flags, and runtime wiring.**
  - `GET/POST/PATCH/DELETE /api/v1/channels/{channel_id}/voice` and
    `PATCH /api/v1/channels/{channel_id}/voice/{user_id}` with the pinned
    shapes and status codes, including optional join bodies, at least one update
    field, and idempotent leave.
  - Channel visibility and permission enforcement at the HTTP boundary;
    moderation requires the matching bits plus hierarchy; unauthenticated
    requests are `401`.
  - Periodic permission/channel reconciler: end sessions on lost visibility or
    connect; stop audio forwarding on lost `SPEAK`; clear video/stream flags on
    lost `STREAM`; end sessions when the channel disappears.
  - Enable `media` and `voice` features when the subsystem is enabled, keep
    `video` false, and add `[media]` configuration with environment overrides,
    validation, and TURN documentation.
  - Wire the service, gateway, HTTP routes, worker goroutine, and shutdown
    ordering in `cmd/nest`; no listener starts with invalid media config.
  - Tests: route matrix, optional body, invalid JSON, flags, moderation
    permissions/hierarchy, disabled 503, feature flags, reconciler outcomes,
    config validation, and shutdown.

- [ ] **Task 5 — Docs, load test, verification, and hand-off.**
  - Add `docs/voice.md` covering session lifecycle, signaling, ICE/TURN
    configuration, firewall/Docker ports, permissions, moderation, failure
    handling, and the known family-binding limitation.
  - Update architecture/gateway/messages/security/deployment/README/PLAN and the
    chunk index. Document the Pion v4 pin and the coturn REST credential
    example.
  - Headless multi-peer test and a short load-test procedure; run
    `make check`, `go test -race ./...`, `make spec-check`,
    `git diff --check`, Docker build/start, and a real-binary smoke test for
    join/roster/update/leave/moderation plus an actual loopback media path.
  - Stop at the N10 boundary.

## Acceptance criteria

- Voice endpoints return the pinned `VoiceSession`, `VoiceRoster`, and
  `VoiceState` shapes and the documented status codes.
- Joining a voice/video channel requires `VIEW_CHANNEL` and `CONNECT`; `SPEAK`
  is required only to publish audio; `STREAM` is required for the video/stream
  flags. Hidden channels return `404`; text channels return `400`; disabled or
  full channels return `503 voice_unavailable`.
- Rejoining the same channel with unchanged flags returns `200` and no duplicate
  event; changing flags emits one `voice.state`; moving channels ends the old
  session with a null state and creates a new session.
- `DELETE` is idempotent and emits a null state only when a session existed.
- `voice.state` events are channel-scoped, include the shared `VoiceState`
  shape, and never contain ICE/TURN credentials.
- Two real Pion peers can negotiate through the SFU, exchange Opus RTP in both
  directions, and survive a server-initiated renegotiation and an ICE restart.
- Server mute/deafen and self-deafen change forwarding without ending the
  session; losing `VIEW_CHANNEL`/`CONNECT` ends it.
- `VOICE_SIGNAL` does not consume sequence numbers, is not replayed, rejects a
  missing `media.v1` capability with `4000`, maps malformed frames to `4000`,
  and maps runtime signaling failures to the pinned in-band error catalog.
- Gateway disconnects end the bound voice session and emit a null
  `voice.state`.
- Media and voice feature flags are true only when voice is configured; video
  remains false.
- Every new source file carries the AGPL header.
- `make check` and `go test -race ./...` are green.

## Verification

```bash
make check
go test -race ./...
make spec-check
git diff --check
docker build -t huginn-nest:dev .
```

## Stop rule

Do not start N11. Update `docs/PROGRESS.md` with a complete hand-off and stop.
