# Video and screen share — Huginn Nest

Video is an optional extension of the voice path. It uses the same REST session,
the same `VOICE_SIGNAL` gateway operation, and the same embedded Pion v4 SFU as
audio. The SFU forwards compressed VP8/VP9 RTP without decoding or transcoding.
Media is DTLS-SRTP encrypted between each client and the nest.

The normative behavior is in `spec/docs/media.md` sections 1, 5, 6, 7.2, 8, and
11. This document describes the nest implementation and its v1 limits.

## Feature gate and configuration

Video is advertised only when the media subsystem and the video path are both
enabled:

```toml
[media]
enabled = true
video_enabled = true
```

`HUGINN_MEDIA_ENABLED` and `HUGINN_MEDIA_VIDEO_ENABLED` are the environment
equivalents. The defaults are `true` for both. When video is off:

- `features.video` is `false`.
- `media.video_codecs` is `[]` in every `VoiceSession`.
- `self_video` and `self_stream` still require `STREAM`, but no video track is
  accepted or forwarded.

`features.media` and `features.voice` are unchanged by `video_enabled`.

## Codecs and SDP

The SFU registers VP8 and VP9 with the standard payload types and RTX. VP8 is
advertised first, then VP9:

```json
"video_codecs": ["vp8", "vp9"]
```

H.264 is not advertised in this build. A client may offer additional codecs; the
answer keeps the common VP8/VP9 sections. An offer with no Opus audio section, or
with video sections but no VP8/VP9, gets a non-fatal `unsupported_media`
`VOICE_SIGNAL` error instead of an opaque Pion failure. An offer that also
contains a valid audio section is accepted, and the unsupported video section is
rejected by the SDP answer.

The SDP profile is the voice profile: one BUNDLE transport, `rtcp-mux`,
ICE/trickle, DTLS-SRTP, and the client as the polite peer. Video uses the same
`voice_session_id` and `negotiation_id` rules as audio.

## Camera and screen share

A camera and a screen share are separate video m-lines. They are separate
sources in the SFU and are forwarded independently. The SFU groups simulcast
layers by the transceiver `mid`; a second m-line always creates a second source.

v1 has no per-track source metadata on the wire. The SFU can forward a camera
and a screen share at the same time, but `voice.state` cannot label which source
is which. `self_video` and `self_stream` are the member's declared state; they
are not a per-track label. A future protocol version may add source metadata, but
this build must not invent a field.

## Simulcast and layer selection

A publisher may send three simulcast encodings with RIDs `q` (lowest), `h`
(middle), and `f` (highest). A track without a RID is a single-layer source and
is treated as full quality.

Layer selection is server-side and per subscriber. The SFU forwards only one
layer per source to each subscriber, so a low-bandwidth subscriber does not
receive the other layers. The default is the highest available layer.

The selection uses REMB received on the subscriber's outgoing video sender:

| Estimated bandwidth | Target layer |
|---|---|
| below 350 kbps | `q` |
| 350 kbps to 1 Mbps | `h` |
| 1 Mbps or more | `f` |

Downgrades happen immediately. Upgrades have a margin (420 kbps and 1.2 Mbps)
so a report hovering at a threshold does not flap between layers. These numbers
are implementation-defined and not a stable API. If a source has no layer at or
below the target, the SFU forwards the closest available layer.

When the selected layer changes, the SFU requests a keyframe with a PLI for the
new layer. A PLI or FIR received from a subscriber is translated to a PLI for
the publisher's selected layer. Keyframe requests are rate-limited per source
(one per second) so a subscriber cannot amplify them into a publisher flood.

Outgoing video sequence numbers and timestamps are rewritten per subscriber so a
layer switch does not jump backwards. Packets from the same video frame keep the
same timestamp. Incoming RTP header extensions are not forwarded verbatim;
Pion's sender path adds the congestion-control extension negotiated with that
subscriber.

There is no client subscription message, layer preference, or bandwidth hint in
v1. `VOICE_SIGNAL` carries only SDP and ICE. A client that needs a lower layer
relies on REMB or on the SFU's default selection; it must not expect a
subscription opcode.

## Permissions

Video uses the existing voice permissions:

- `VIEW_CHANNEL` to see the channel, roster, and video events.
- `CONNECT` to join.
- `STREAM` to publish a camera or screen track and to set `self_video` or
  `self_stream`.
- `SPEAK` only gates audio. A listen-only member may still publish video if they
  hold `STREAM`.

A member without `STREAM` can still negotiate a video m-line, but the SFU drains
it without forwarding and does not attach it to subscribers. This keeps a
permission failure from breaking the audio session.

Losing `STREAM` stops video forwarding at the next packet, clears the member's
`self_video`/`self_stream` state, and emits one `voice.state`. The session, audio,
and roster stay. Regaining `STREAM` resumes forwarding without a rejoin.

Audio mute and deafen do not affect video. A self-deafened or server-deafened
member still receives video; a server-muted publisher still sends video. Only
`STREAM` gates video.

Leaving, moving channels, losing `VIEW_CHANNEL`/`CONNECT`, a gateway-family
disconnect, a fatal signaling error, and shutdown close the participant's peer
connection and remove every subscriber track for that publisher.

## Bandwidth and capacity

Video multiplies the bandwidth cost of a channel. The nest does not transcode,
so the publisher's selected layer is the cost; three simulcast layers cost the
publisher roughly three times one layer on the uplink. Plan for:

- The configured `max_participants` still bounds the channel.
- Each subscriber receives one layer per active source. A channel with many
  camera and screen sources has a fan-out cost proportional to participants
  times sources.
- The ICE UDP range in `[media].udp_port_min`/`udp_port_max` must have enough
  ports for the participant count and must be published through Docker or the
  firewall. Media never goes through the HTTP reverse proxy.
- TURN is recommended for NATed nests. Video shares the TURN allocation and
  credential model with voice.

The SFU does not implement layer liveness timeouts. If a publisher stops sending
one simulcast layer without renegotiating, the last-known layer set remains until
the track closes or another layer replaces it.

## Logging and privacy

Video forwarding logs lifecycle and failures without logging SDP bodies, ICE
candidates, TURN credentials, IP addresses, or media contents. The SFU sees
media by design; it is the nest operator's server, the same trust boundary as the
rest of the nest.

Metrics for packet counts, jitter, loss, and selected layers are not implemented
in N11. They remain a recorded gap for N13.

## Verification

Headless Pion tests cover:

- VP8 camera forwarding and a separate screen-share source.
- Simulcast layer existence, default highest-layer forwarding, REMB-driven
  down-switch and up-switch, per-subscriber independence, and the hysteresis
  margins.
- Sequence-number and timestamp continuity across a layer switch.
- Publishing with and without `STREAM`, live permission loss and regain, state
  clearing, mute/deafen independence, late subscribers, leave, and shutdown
  cleanup.

Run them with:

```bash
go test ./internal/media -run 'TestSFUVideo|TestRewriteVideoHeader|TestVideo' -count=1 -v
go test -race ./internal/media -count=1
```
