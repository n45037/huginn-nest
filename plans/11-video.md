# N11 — Video and screen share

Status: in progress
Goal: turn the N10 video state carriers into a real video path: advertise VP8/VP9
when video is enabled, accept camera and screen-share tracks from members holding
`STREAM`, forward one simulcast layer per subscriber, choose layers server-side
from REMB bandwidth hints, request keyframes, and stop forwarding when `STREAM`
is lost. Add headless multi-peer coverage and documentation.
Prerequisites: N10 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/media.md` sections 1, 2, 5, 6, 7.2, 8, and 11,
`spec/docs/adr/0009-media-signaling.md`, `spec/docs/events.md` section 12,
`spec/docs/permissions.md` sections 2 and 5,
`spec/schemas/nest/voice-media-policy.yaml`,
`spec/schemas/nest/voice-session.yaml`,
`spec/schemas/nest/voice-state.yaml`,
`spec/schemas/gateway/voice-signal.yaml`, and the Voice operations in
`spec/openapi/nest.v1.yaml`.

## Protocol decisions and gaps recorded before coding

- v1 has no client subscription message, layer preference field, or bandwidth
  hint in `VOICE_SIGNAL`, REST, or dispatches. Layer selection is entirely
  server-side, which section 7.2 of `media.md` permits ("The SFU selects layers
  per subscriber and may change them without renegotiation"). Do not add a
  subscription opcode or field in this chunk.
- v1 has no track-source metadata. A camera and a screen share are separate
  video m-lines; the SFU forwards them as separate sources but cannot label a
  source as camera or screen on the wire. `self_video`/`self_stream` remain the
  member's declared state. The absence of per-track source metadata is a protocol
  gap for a future version; do not invent a `source` field on `VoiceState` or a
  new signal type.
- The SFU groups simulcast layers by transceiver `mid`. RIDs `q`, `h`, and `f`
  are ordered lowest to highest as the pinned spec defines. A track without a
  RID is a single-layer source. Unknown RIDs are accepted and treated as
  additional layers; they must not break negotiation.
- Video codecs are VP8 and VP9, in that preference order. H.264 stays optional
  and is not advertised. `media.video_codecs` is empty when video is disabled.
- `features.video` is true only when media is enabled and the video path is
  enabled in configuration; `features.media` and `features.voice` are unchanged.
- A member needs `STREAM` to publish video. The SFU accepts and drains a video
  track it cannot forward rather than failing the whole SDP offer, so audio and
  the rest of the session stay usable. Losing `STREAM` stops forwarding video
  and screen tracks immediately at the next packet; the session and roster stay.
- Self-mute, server-mute, self-deafen, and server-deafen do not stop video
  forwarding. Only `STREAM` does; the spec ties video to `STREAM`, not audio
  flags.
- The server rewrites outgoing video sequence numbers and timestamps per
  subscriber so switching simulcast layers does not break RTP continuity. Incoming
  header extensions are not forwarded verbatim; Pion's sender interceptors add
  the outgoing congestion-control extension for the subscriber's negotiation.
- Bandwidth hints use REMB received on a subscriber's video sender. Without a
  hint the SFU forwards the highest layer. Thresholds are implementation-defined
  and not a stable API. Layer switches request a PLI from the publisher for the
  newly selected layer, rate-limited per source.
- PLI/FIR received from a subscriber is translated into a publisher keyframe
  request for the currently selected layer, rate-limited. The SFU does not
  decode or transcode video.
- Metrics remain a recorded gap for N13. Video forwarding logs lifecycle and
  failures without logging SDP or IP addresses.

## Tasks (5)

- [ ] **Task 1 — Video configuration, codec policy, and feature flags.**
  - Add `media.video_enabled` (TOML) and `HUGINN_MEDIA_VIDEO_ENABLED` with
    validation and a default that keeps video on when media is on.
  - Register VP8 and VP9 in the Pion media engine when video is enabled; leave
    the media engine audio-only when it is not.
  - Advertise `video_codecs` as `["vp8", "vp9"]` when video is enabled and `[]`
    otherwise; expose `features.video` accordingly and keep `features.media` /
    `features.voice` behavior.
  - Accept offers with audio plus video when video is enabled; still reject an
    offer with no Opus audio. Return `unsupported_media` for a video-only or
    unsupported-video offer rather than failing opaquely.
  - Tests: config defaults/env/validation, policy advertisement, feature flags,
    media-engine registration, SDP classification, and existing HTTP/session
    fixtures updated from empty video codecs to the enabled set.
  - Update `nest.example.toml`, `.env.example`, and the `[media]` docs.

- [ ] **Task 2 — SFU video receive and simulcast forwarding.**
  - Accept one or more video m-lines per publisher, group simulcast layers by
    transceiver `mid`, and treat a separate m-line as a separate source (camera
    and screen share).
  - Create one outgoing video `TrackLocalStaticRTP` per publisher source per
    subscriber, negotiate it like audio, and attach existing sources to new
    subscribers.
  - Forward only the selected layer. Rewrite sequence numbers and timestamps per
    subscriber so a layer switch does not create a backward jump; strip incoming
    header extensions and let the sender path add outgoing ones.
  - Drain and drop video tracks from publishers without `STREAM`; do not fail
    their offer. Remove subscriber tracks when a publisher leaves, a source
    disappears, or all layers are gone.
  - Tests with headless Pion peers: camera forwarding, a second screen-share
    source, simulcast layer existence, subscriber tracks added/removed with
    renegotiation, and video cleanup on leave.

- [ ] **Task 3 — Layer selection, bandwidth hints, and keyframes.**
  - Choose the highest available layer by default; use REMB on each
    subscriber's video sender to lower the selected layer and raise it again
    when bandwidth recovers. Keep the selection per subscriber and per source.
  - Translate subscriber PLI/FIR into a rate-limited PLI to the publisher's
    selected layer; request a keyframe when a source is created or a subscriber
    switches layers.
  - Keep a single packet path per selected layer: no duplicate forwarding, no
    queue growth, and no unbounded PLI traffic.
  - Tests: default highest layer, REMB-driven down-switch and up-switch,
    per-subscriber independence across two subscribers, PLI rate limiting, and
    continuity of sequence numbers and timestamps across a switch.

- [ ] **Task 4 — STREAM permission and lifecycle enforcement for video.**
  - Publish the effective `STREAM` bit into the SFU participant flags; gate
    forwarding at packet time so a live permission loss stops video at once.
  - On lost `STREAM`, clear the member's `self_video`/`self_stream` state and
    emit one `voice.state`; keep the session, audio, and roster intact. Regaining
    `STREAM` permits publishing again without a rejoin.
  - Ensure video forwarding ignores audio mute/deafen flags, that self-deaf
    subscribers still receive video, and that a server-deafened subscriber still
    receives video.
  - Verify cleanup paths: leave, move, gateway family disconnect, fatal signal,
    reconciler end, and shutdown close video senders and do not leak goroutines.
  - Tests: join without `STREAM` and a video offer; live permission loss and
    regain; state flag clearing; mute/deafen independence; shutdown/leave
    cleanup; race detector.

- [ ] **Task 5 — Headless multi-peer verification, docs, and hand-off.**
  - Add a multi-peer video test with three participants, one publisher using
    simulcast, one camera-only publisher, and two subscribers; assert layer
    selection, screen-share separation, and permission revocation.
  - Add `docs/video.md` covering codecs, simulcast RIDs, screen-share transport,
    layer selection/REMB behavior, keyframes, permissions, bandwidth planning,
    port/firewall notes, and the v1 source-metadata and subscription gaps.
  - Update `docs/voice.md`, architecture/security/deployment/README/PLAN and the
    chunk index; record the new config key and the video feature gate.
  - Run `make check`, `go test -race ./...`, `make spec-check`,
    `git diff --check`, and a Docker build. Run a real-binary smoke test for
    join/update/leave with video flags and, where a headless peer can run,
    loopback VP8 RTP through the SFU.
  - Update `docs/PROGRESS.md` with status, traps, gaps, and the N12 hand-off.
