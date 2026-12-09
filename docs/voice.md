# Voice — Huginn Nest

v1 voice is WebRTC audio through the nest's embedded Pion v4 SFU. REST creates,
updates, and ends sessions; the gateway carries SDP and trickle ICE in
`VOICE_SIGNAL`; media flows directly between each client and the nest over
DTLS-SRTP. The SFU forwards Opus RTP without transcoding.

N11 adds VP8/VP9 video and screen-share forwarding behind `features.video`. Read
`docs/video.md` for the codec, simulcast, layer-selection, and permission
behavior. When video is disabled, `media.video_codecs` is empty and
`features.video` is false.

## Feature flags and configuration

Voice is gated by the `media` and `voice` discovery flags. Both are `true` only
when `[media].enabled` is set (the default). With media disabled:

- `POST /api/v1/channels/{channel_id}/voice` returns
  `503 voice_unavailable` with `reason: "disabled"`.
- `VOICE_SIGNAL` closes the gateway with `4000`.
- Roster reads stay available so a stale client can render an empty room.

See `nest.example.toml` for the complete `[media]` block. The important values:

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `true` | Umbrella switch for joins and signaling |
| `video_enabled` | `true` | VP8/VP9 and screen-share forwarding; `false` is audio-only |
| `stun_urls` | `[]` | Advertised STUN URLs for clients |
| `turn_urls` | `[]` | Advertised TURN URLs for clients |
| `turn_secret` | `""` | coturn REST shared secret; required with TURN |
| `turn_credential_ttl` | `1h` | Lifetime of a generated TURN credential |
| `public_ip` | `""` | 1:1 NAT address advertised in host candidates |
| `udp_port_min` / `udp_port_max` | `0` / `0` | ICE UDP relay range; both zero means ephemeral |
| `max_participants` | `50` | Per-channel SFU capacity |
| `opus_channels` | `2` | Advertised mono/stereo policy |
| `opus_frame_duration_ms` | `20` | 10, 20, 40, or 60 |
| `opus_max_bitrate_bps` | `64000` | Advertised per-participant limit |
| `opus_dtx` / `opus_fec` | `true` | Advertised Opus options |
| `reconcile_interval` | `30s` | Live permission/channel re-check period |

Environment overrides use the same names with a `HUGINN_MEDIA_` prefix, for
example `HUGINN_MEDIA_PUBLIC_IP`, `HUGINN_MEDIA_STUN_URLS`,
`HUGINN_MEDIA_TURN_URLS`, `HUGINN_MEDIA_TURN_SECRET`, and
`HUGINN_MEDIA_UDP_PORT_MIN`. URL lists are comma-separated. Invalid media
configuration stops startup before the listener opens.

## Session lifecycle

A session is bound to one user, one voice or video channel, and the
refresh-token family of the gateway connection. v1 allows at most one voice
session per user per nest, and sessions are in memory: a restart ends every
session.

1. `POST /api/v1/channels/{channel_id}/voice` with an optional
   `VoiceJoinRequest`. The server checks `VIEW_CHANNEL`, `CONNECT`, and
   `STREAM` (for `self_video`/`self_stream`), creates or replaces the session,
   opens a PeerConnection, and returns a `VoiceSession`. A new session is `201`;
   an idempotent rejoin with unchanged flags is `200` and emits no event.
2. The server emits `voice.state` for the joining member to channel viewers.
3. The client creates a PeerConnection with the returned `ice_servers` and
   `media` policy, adds its microphone track when it may speak, creates an
   offer, and sends it in `VOICE_SIGNAL`.
4. The server answers; both sides trickle ICE. The server offers when its
   remote track set changes.
5. `DELETE /api/v1/channels/{channel_id}/voice` ends the session. The server
   closes the PeerConnection and emits `voice.state` with `channel_id: null`.
   Leave is idempotent.
6. A gateway disconnect for the bound token family, a lost channel, lost
   `VIEW_CHANNEL`/`CONNECT`, a fatal signal error, or shutdown ends the session
   the same way.

Joining a different voice channel is a move: the old session ends with a null
state, the old `voice_session_id` becomes invalid immediately, and a new session
with a new ID is created. The client must discard the old PeerConnection.

`voice_session_id` is an opaque 16–128 character URL-safe identifier. It is not
a credential and must not be used for authentication.

### Endpoints

| Method | Path | Success |
|---|---|---|
| `GET` | `/api/v1/channels/{channel_id}/voice` | `200 VoiceRoster` |
| `POST` | `/api/v1/channels/{channel_id}/voice` | `201` or `200 VoiceSession` |
| `PATCH` | `/api/v1/channels/{channel_id}/voice` | `200 VoiceSession` |
| `DELETE` | `/api/v1/channels/{channel_id}/voice` | `204` |
| `PATCH` | `/api/v1/channels/{channel_id}/voice/{user_id}` | `200 VoiceState` |

All require a bearer token. A hidden channel returns `404`; a text channel
returns `400 invalid_request`; a disabled or full channel returns
`503 voice_unavailable` with `details.reason` `disabled` or `capacity`.
`self_video`/`self_stream` without `STREAM` return `403`. An update or
moderation request with no fields returns `400`. A self update without an
active session in that channel returns `409 conflict`; moderating a target who
is not in the channel returns `409 conflict`.

## Gateway signaling

`VOICE_SIGNAL` is not a dispatch. It consumes no sequence number, is never
stored in the resume buffer, and is never replayed.

```json
{
  "op": "VOICE_SIGNAL",
  "d": {
    "voice_session_id": "vs_01ARZ3NDEKTSV4RRFFQ69G5FAV",
    "type": "offer",
    "negotiation_id": "negotiation-0001",
    "sdp": "v=0\r\n..."
  }
}
```

- The client sends `offer`, `answer`, and `ice`; the server sends `offer`,
  `answer`, `ice`, and `error`. A client error frame is a protocol violation.
- The connection must have advertised `media.v1` in `IDENTIFY.d.capabilities`.
  Without it, `VOICE_SIGNAL` closes with `4000`.
- A malformed frame, an unknown signal type, a missing required field, an
  oversized SDP (>256 KiB), or an oversized candidate (>2048 bytes) closes
  `4000`.
- A candidate for a stale negotiation is discarded. `candidate: null` is
  end-of-candidates.
- The client is the polite peer (`polite: true`); the server is impolite. A
  client offer that arrives while the server has an outstanding offer receives
  a non-fatal `negotiation_conflict`. The client rolls back, answers the server
  offer, then retries.
- ICE restart is a new offer with new `ufrag`/`pwd` and a fresh
  `negotiation_id`. The session and `voice_session_id` stay valid.
- The gateway applies an outer frame budget; the media service applies a
  per-session signal budget. Excess signaling produces an in-band non-fatal
  `rate_limited`; sustained abuse closes the gateway with `4009`.

Signaling error codes are the pinned catalog from `spec/docs/errors.md`:
`invalid_sdp`, `invalid_candidate`, `unknown_session`, `session_expired`,
`negotiation_conflict`, `unsupported_media`, `rate_limited`, and `internal`.
`fatal` is authoritative. A fatal error ends the voice session; the client must
close its PeerConnection and leave or join again.

## ICE, TURN, and NAT

The SFU always gathers host candidates. Clients use the `ice_servers` returned
by join; the nest itself does not use STUN/TURN for its own candidates.

- `public_ip` rewrites published host candidates for a 1:1 NAT.
- `udp_port_min`/`udp_port_max` bound the ICE UDP ports. Both must be set, must
  be at least 1024, and must fit inside the firewall and Docker port mapping.
- ICE-TCP is enabled as a fallback. TCP candidates use the same UDP port range
  where the stack permits.
- A nest reachable from the internet should advertise STUN and, behind NAT,
  TURN. `ice_servers` may be empty on loopback or LAN-only deployments.

### coturn REST credentials

TURN uses coturn's ephemeral REST credential scheme. Configure coturn with
`use-auth-secret` and `static-auth-secret=<turn_secret>`, then set the same
secret in `[media]`:

```toml
[media]
turn_urls = ["turns:turn.example.test:5349"]
turn_secret = "replace-with-a-long-random-secret"
turn_credential_ttl = "1h"
```

For each session the nest returns:

```text
username   = <unix-expiry>:<user_id>
credential = base64(HMAC-SHA1(turn_secret, username))
```

Credentials are scoped to the session and are never logged or placed in
`voice.state` or `voice.speaking`. TURN URLs without a secret of at least 16
characters are a configuration error. If credentials expire mid-session, the
established ICE path keeps working; a later ICE restart may require leaving and
joining again.

### Firewall and Docker

Expose the HTTP port and the UDP media range. With the example compose file:

```yaml
ports:
  - "8080:8080"
  - "50000-50100:50000-50100/udp"
```

```dotenv
HUGINN_MEDIA_UDP_PORT_MIN=50000
HUGINN_MEDIA_UDP_PORT_MAX=50100
HUGINN_MEDIA_PUBLIC_IP=203.0.113.7
```

Open the same UDP range on the host firewall. Behind a 1:1 NAT, set
`public_ip` to the external address. Do not proxy WebRTC media through the
reverse proxy; only HTTP and the WebSocket gateway belong there.

## Media policy

- Opus only, 48 kHz, mono or stereo. The advertised default is stereo, 20 ms
  frames, 64 kbps maximum, in-band FEC and DTX on.
- The SFU forwards RTP; it does not decode, mix, or transcode. Jitter buffers,
  packet-loss concealment, AEC, noise suppression, and gain control are client
  responsibilities.
- A member without `SPEAK` joins listen-only. If an audio track appears anyway,
  the SFU does not forward it.
- Server mute and self mute stop forwarding the publisher's audio. Server
  deafen and self deafen stop sending other participants' audio to that
  member. Flags never remove the member from the roster and never end the
  session.
- `voice.speaking` is derived by the SFU from RTP arrival plus a 500 ms silence
  timer and is advisory and rate-limited. The lasting roster record is
  `voice.state`.

## Permissions and moderation

- `VIEW_CHANNEL`: see the channel, roster, and voice events.
- `CONNECT`: join a voice or video channel.
- `SPEAK`: publish microphone audio.
- `STREAM`: publish video or screen tracks and set `self_video`/`self_stream`.
- `MUTE_MEMBERS`: server-mute another participant.
- `DEAFEN_MEMBERS`: server-deafen another participant.

A moderator must strictly outrank the target unless they are the owner or hold
`ADMINISTRATOR`. Moderation is channel-scoped: the target must be in the same
voice channel.

The nest re-checks live sessions every `reconcile_interval`. Losing
`VIEW_CHANNEL` or `CONNECT` ends the session; losing `SPEAK` stops audio
forwarding but keeps the member as listen-only; losing `STREAM` stops video and
screen forwarding at the next packet and clears the video/stream flags. Existing
server mute/deafen flags survive losing `MUTE_MEMBERS`/`DEAFEN_MEMBERS`; a
moderator with the remaining bit can clear them.

## Failure handling

| Condition | Behavior |
|---|---|
| Media disabled | Join `503 voice_unavailable` (`disabled`); signaling closes `4000` |
| Channel full | Join `503 voice_unavailable` (`capacity`) |
| PeerConnection creation fails | Join `503 voice_unavailable` (`sfu_unavailable`) |
| Text channel | Join/roster/leave `400 invalid_request` |
| Hidden or missing channel | `404 not_found` |
| Wrong active session | Update/moderation `409 conflict` |
| Malformed `VOICE_SIGNAL` | Gateway close `4000` |
| Sustained signaling abuse | Gateway close `4009` |
| Fatal runtime signaling error | In-band `VOICE_SIGNAL error` with `fatal: true`; session ends |
| Gateway connection closes | Bound session ends; `voice.state` with null `channel_id` |
| Nest shutdown | All sessions end, PeerConnections close, nullable states publish |

Sessions do not resume. A gateway reconnect ends the session; the client joins
again. Clients should leave explicitly before closing the gateway.

## Known limitations

- The v1 wire contract cannot name an individual gateway connection in a REST
  join. A session is bound to the authenticated user and the refresh-token
  family, so any connection in that family closing ends the session. A user
  with two connections that share a family should keep them open or expect the
  session to end when either closes.
- Voice sessions are in memory. A restart ends every session and emits no
  persisted history; clients rejoin.
- Video, screen share, simulcast forwarding, and per-subscriber layer selection
  are described in `docs/video.md`. v1 has no subscription message or per-track
  source metadata; selection is server-side.
- SFU metrics do not exist yet; the contract's metric names remain a gap for
  N13. Lifecycle and forwarding failures are logged without SDP, ICE, TURN
  credentials, or addresses.
- There is no admin API for kicking a participant from voice. Moderators set
  server mute/deafen; removing `CONNECT` ends the session on the next
  reconcile.

## Testing and load procedure

The headless media tests use real Pion peers on loopback:

```bash
go test ./internal/media/ -run 'TestSFU' -count=1 -v
go test ./internal/media/ -run 'TestSFUMultiPeerFanOut' -count=50
go test ./internal/media/ -race -count=1
go test ./internal/gateway/ -run 'TestVoice' -race -count=1
go test ./internal/http/ -run 'TestVoice' -race -count=1
```

`TestSFUMultiPeerFanOut` connects three peers to one channel and verifies
fan-out; repeat with `-count` to shake out races and timing. The test peers
generate Opus RTP without a real encoder, so failures point at signaling, ICE,
or forwarding rather than codec behavior. For a manual load test, run the nest
with a bounded UDP range, join N clients on one machine with
`[media].max_participants` raised, and watch `internal/media` logs for peer
connection failures and packet forwarding errors.
