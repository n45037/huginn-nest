# Media

Status: draft, v1. Normative for voice sessions, the `VOICE_SIGNAL` gateway
operation, ICE and SDP behavior, codec policy, and media permissions. Schemas
define the bytes; this document defines the behavior that schemas cannot
express. Lifecycle, heartbeat, and resume rules live in
[`gateway.md`](gateway.md). Event sequencing and authorization live in
[`events.md`](events.md). Permission bits live in [`permissions.md`](permissions.md).
Shared REST conventions live in [`conventions.md`](conventions.md).

All IDs, tokens, credentials, SDP bodies, hostnames, and addresses in examples
are test-only values. Never use them outside fixtures and documentation.

## 1. Scope and transport

v1 voice is a WebRTC media path with gateway signaling:

- REST creates, updates, and ends a voice session.
- The gateway carries SDP offers and answers, trickle ICE candidates, and
  signaling errors in `VOICE_SIGNAL` frames.
- Media travels directly between each client and the nest's SFU over WebRTC
  UDP. ICE-TCP is the fallback when UDP is blocked.
- The SFU forwards RTP without transcoding. It is part of the nest and is
  operated by the nest owner.
- One PeerConnection exists per participant per voice channel. A participant
  publishes an Opus audio track and may publish video or screen tracks when
  `features.video` is enabled.
- No media, SDP, or ICE data travels in REST bodies, URLs, or `DISPATCH`
  events.

Feature flags from the discovery document gate the surface:

| Flag | Meaning |
|---|---|
| `media` | Umbrella flag for the media subsystem |
| `voice` | Voice sessions and the `VOICE_SIGNAL` operation; absent means inherit `media` |
| `video` | Video and screen tracks; absent means inherit `media` |

A client MUST NOT call the voice endpoints or send `VOICE_SIGNAL` unless the
effective voice flag is true. A server MUST NOT accept a voice join when the
effective voice flag is false; it returns `503 voice_unavailable`. A client MUST
NOT request video or screen tracks unless the effective video flag is true.

The first public release targets voice. Video codecs, simulcast, and screen
sharing are defined here so implementations do not invent a second signaling
shape later, but they are not required for the first release.

## 2. Session lifecycle

A voice session is bound to one authenticated user, one gateway connection, and
one voice or video channel. v1 allows at most one voice session per user per
nest.

1. The client calls `POST /api/v1/channels/{channel_id}/voice` with an optional
   `VoiceJoinRequest`.
2. The server checks `VIEW_CHANNEL`, `CONNECT`, `SPEAK`, and `STREAM` as
   described in section 8, creates or replaces the session, and returns a
   `VoiceSession`.
3. The server emits `voice.state` for the joining member to channel viewers.
4. The client creates a PeerConnection using the returned ICE servers and media
   policy, adds its microphone track when it may speak, creates an offer, and
   sends it in `VOICE_SIGNAL`.
5. The server answers in `VOICE_SIGNAL`; both sides exchange trickle ICE
   candidates.
6. The server sends offers when the remote track set changes; the client
   answers.
7. The client calls `DELETE /api/v1/channels/{channel_id}/voice` to leave, or
   the session ends because the gateway connection closes, the channel or
   permission disappears, or the server shuts down.
8. On any ending, the server closes the PeerConnection and emits `voice.state`
   with `channel_id` null.

Joining a different voice channel is a move. The server ends the old session,
emits `voice.state` with the old channel and `channel_id` null, then joins the
new channel and emits `voice.state` for the new channel. The old
`voice_session_id` is invalid immediately after the move. A client that sees
the new state MUST discard the old session and its PeerConnection.

Joining the same channel again is idempotent when the requested flags match the
current state: the server returns the existing `VoiceSession` with `200` and
does not emit a duplicate event. When the flags differ, the server applies them
as an update and emits `voice.state`.

Voice sessions are not resumed. A gateway reconnect, nest restart, or SFU
failure ends the session; the client reconnects the gateway and joins again. A
client SHOULD leave explicitly before closing the gateway so other members see
the roster change immediately.

## 3. Join, update, leave, and roster

All voice endpoints require bearer authentication. A hidden channel returns
`404 not_found`, not `403`, so the channel's existence does not leak.

### 3.1 Join

`POST /api/v1/channels/{channel_id}/voice`

The optional JSON body is a `VoiceJoinRequest`:

```json
{
  "self_mute": true,
  "self_deaf": false,
  "self_video": false,
  "self_stream": false
}
```

- Omitted flags default to `false`.
- The channel must be of type `voice` or `video`. A text channel returns
  `400 invalid_request`.
- `self_deaf` means the member does not receive other participants' audio. A
  deafened member is muted locally by the client but `self_mute` remains a
  separate flag.
- `self_video` and `self_stream` require `STREAM`. A request without it returns
  `403 forbidden`.
- A member without `SPEAK` may join in listen-only mode. The client MUST NOT
  publish an audio track, and the server MUST NOT forward one if it appears.
- A new session returns `201`. Re-joining the same channel with unchanged flags
  returns `200` with the existing session.

The response is a `VoiceSession`:

```json
{
  "voice_session_id": "test-only-voice-session-0001",
  "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "user_id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "self_mute": false,
  "self_deaf": false,
  "self_video": false,
  "self_stream": false,
  "server_mute": false,
  "server_deaf": false,
  "polite": true,
  "ice_servers": [
    {
      "urls": [
        "stun:stun.example.test:3478"
      ]
    },
    {
      "urls": [
        "turns:turn.example.test:5349"
      ],
      "username": "test-only-turn-user",
      "credential": "test-only-turn-credential"
    }
  ],
  "media": {
    "audio_codecs": [
      "opus"
    ],
    "video_codecs": [],
    "opus": {
      "sample_rate_hz": 48000,
      "channels": 2,
      "frame_duration_ms": 20,
      "max_bitrate_bps": 64000,
      "dtx": true,
      "fec": true
    },
    "max_participants": 50
  },
  "participants": [
    {
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "user_id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "self_mute": false,
      "self_deaf": false,
      "server_mute": false,
      "server_deaf": false,
      "voice_session_id": "test-only-voice-session-0001",
      "self_video": false,
      "self_stream": false
    }
  ]
}
```

`participants` is the roster after the join, including the joining member. It
lets the client render the roster before the first `voice.state` event arrives.
Every participant has a non-null `channel_id` equal to the session channel.

### 3.2 Update self state

`PATCH /api/v1/channels/{channel_id}/voice`

The body is a `VoiceUpdateRequest` with at least one of `self_mute`,
`self_deaf`, `self_video`, or `self_stream`:

```json
{
  "self_mute": false,
  "self_deaf": true
}
```

- The caller must have an active session in the channel. Otherwise the server
  returns `409 conflict`.
- `self_video` and `self_stream` require `STREAM`; the server returns
  `403 forbidden` without it.
- The response is the updated `VoiceSession`. The server emits `voice.state` to
  channel viewers, including the caller.
- Enabling `self_deaf` does not change `self_mute`. The client remains
  responsible for not publishing audio while deafened if it chooses that
  behavior.

### 3.3 Leave

`DELETE /api/v1/channels/{channel_id}/voice`

- Returns `204` when the session ended.
- The operation is idempotent: if the caller has no session in the channel, it
  still returns `204` after the channel visibility check.
- If a session existed, the server closes the PeerConnection and emits
  `voice.state` with `channel_id` null.
- A hidden channel returns `404 not_found`.

### 3.4 Roster

`GET /api/v1/channels/{channel_id}/voice`

Returns the current roster:

```json
{
  "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "participants": []
}
```

- Requires `VIEW_CHANNEL`.
- `participants` is always present, even when empty.
- The roster is authoritative for initial state and reconnect. Live changes
  arrive as `voice.state` events.
- The roster never contains secrets such as TURN credentials.

### 3.5 Moderator state changes

`PATCH /api/v1/channels/{channel_id}/voice/{user_id}`

The body is a `VoiceModerationRequest` with at least one of `server_mute` or
`server_deaf`:

```json
{
  "server_mute": true,
  "server_deaf": false
}
```

- Requires `MUTE_MEMBERS` for `server_mute` and `DEAFEN_MEMBERS` for
  `server_deaf`.
- The moderator must be allowed to act on the target by role hierarchy. The
  owner and `ADMINISTRATOR` bypass the hierarchy, as with other moderation.
- The target must be in the same voice channel. Otherwise the server returns
  `409 conflict`.
- The response is the target's updated `VoiceState`. The server emits
  `voice.state` to channel viewers.
- `server_mute` stops the SFU from forwarding the target's audio to others. The
  target can still hear others. `server_deaf` stops the SFU from sending other
  participants' audio to the target. The flags are independent.
- A member who is server-muted may still send signaling and remain in the
  roster. Unmuting resumes forwarding without a new join.

## 4. Session identifiers and ICE servers

`voice_session_id` is an opaque identifier of 16 to 128 URL-safe characters. It
is not a credential and MUST NOT be used for authentication. It is bound to one
user, one channel, and one gateway connection. A new join invalidates the
previous value.

`ice_servers` is an array of RTCIceServer-shaped objects:

- `urls` is a non-empty array of `stun:`, `stuns:`, `turn:`, or `turns:` URLs.
- A TURN entry MUST include `username` and `credential`.
- Credentials are ephemeral, scoped to the session, and MUST NOT be logged,
  included in gateway events, or reused after the session ends.
- STUN is configured by default. TURN is optional and is documented by the
  operator. A nest behind NAT SHOULD provide TURN.
- `ice_servers` may be empty only for loopback or LAN-only deployments where
  host candidates are sufficient. A nest reachable across the internet SHOULD
  advertise at least one STUN or TURN server.
- If TURN credentials expire during a long session, the client keeps the
  established ICE path. A new ICE restart may require leaving and joining again.

The `media` object is the codec and capacity policy described in section 7.
`polite` is `true` in v1: the client is the polite peer in the negotiation
described in section 5.5. A client MUST honor the field rather than assume it.

## 5. Gateway signaling

`VOICE_SIGNAL` is a gateway message, not a dispatch:

```json
{
  "op": "VOICE_SIGNAL",
  "d": {
    "voice_session_id": "test-only-voice-session-0001",
    "type": "offer",
    "negotiation_id": "test-only-negotiation-0001",
    "sdp": "v=0\r\n..."
  }
}
```

- It does not consume a sequence number, is not replayed by resume, and is not
  stored in the resume buffer.
- The client sends `offer`, `answer`, and `ice`. The server sends `offer`,
  `answer`, `ice`, and `error`. A client MUST NOT send `error`.
- `voice_session_id` MUST identify an active session owned by the authenticated
  user. An unknown, expired, or foreign ID produces an `error` with
  `fatal: true`; the client leaves or joins again.
- The message is rate-limited. Excessive signaling produces a non-fatal
  `rate_limited` error; repeated abuse closes the gateway with `4009`.
- A malformed `VOICE_SIGNAL` frame, including an unknown `type`, closes the
  gateway with `4000`.
- There is no `VOICE_STATE` gateway op. Self state changes use REST `PATCH`;
  the server fans out `voice.state`. The earlier master-plan sketch listed a
  bidirectional `VOICE_STATE` op; v1 does not define it because it would
  duplicate the REST mutation and the P03 dispatch.

### 5.1 Offer and answer

1. After a successful join, the client creates a PeerConnection with the
   returned ICE servers, adds the tracks it is allowed to publish, and creates
   an offer.
2. The client sends `VOICE_SIGNAL` with `type: "offer"`, a fresh
   `negotiation_id`, and `sdp`.
3. The server applies the offer and replies with `type: "answer"`, the same
   `negotiation_id`, and its `sdp`.
4. The server may send a new `offer` with a fresh `negotiation_id` when the set
   of remote tracks changes. The client replies with `answer` and the same
   `negotiation_id`.
5. `negotiation_id` is an opaque, URL-safe string chosen by the offerer. It is
   unique per offer and is echoed in the answer. It lets both sides discard
   stale answers and ICE candidates.

The client is the polite peer. If it receives a server offer while it has an
outstanding local offer, it MUST roll back its local offer, answer the server
offer, and then send its offer again with a fresh `negotiation_id`. The server
is the impolite peer: if it receives a client offer while it has an outstanding
offer, it sends a non-fatal `negotiation_conflict` error and ignores the client
offer. The client retries after the server answer. This is the WebRTC perfect
negotiation pattern with fixed roles.

### 5.2 Trickle ICE

- Each candidate is sent as `type: "ice"` with the current `negotiation_id` and
  a `candidate` object.
- `candidate` is the ICE candidate attribute string without the `a=` prefix.
- `sdp_mid`, `sdp_mline_index`, and `username_fragment` are copied from the
  candidate and may be null when unknown.
- `candidate: null` signals end-of-candidates for that negotiation.
- A candidate for an unknown or stale `negotiation_id` is discarded; it is not
  a fatal error.
- Both sides MUST support trickle ICE. Non-trickle SDP with all candidates is
  accepted but is not the preferred path.

### 5.3 Errors

The server sends `type: "error"` when it cannot apply a signal:

```json
{
  "op": "VOICE_SIGNAL",
  "d": {
    "voice_session_id": "test-only-voice-session-0001",
    "type": "error",
    "code": "invalid_sdp",
    "message": "The SDP offer could not be applied.",
    "fatal": false
  }
}
```

The canonical `VOICE_SIGNAL` error catalog is in [`errors.md`](errors.md).
`fatal` is authoritative. A fatal error means the session is over; the client
MUST close its PeerConnection and leave or join again. A non-fatal error means
the session remains usable. Unknown codes are treated according to `fatal`.

### 5.4 Signaling limits

- SDP is limited to 256 KiB per message. The gateway's
  `HELLO.max_payload_bytes` is the outer limit.
- A candidate string is limited to 2048 bytes.
- Servers SHOULD allow at least 20 signals per second per session and MUST
  apply a burst limit. The exact limit is implementation-defined and is not a
  stable API.
- A server MUST NOT queue unbounded SDP or candidates for a slow client. It
  SHOULD drop stale candidates and send `rate_limited` rather than grow memory.

### 5.5 Negotiation example

Test-only sequence:

```text
client → server  VOICE_SIGNAL offer  negotiation_id=n1 sdp=<offer>
server → client  VOICE_SIGNAL answer negotiation_id=n1 sdp=<answer>
client → server  VOICE_SIGNAL ice    negotiation_id=n1 candidate=<host>
server → client  VOICE_SIGNAL ice    negotiation_id=n1 candidate=<srflx>
client → server  VOICE_SIGNAL ice    negotiation_id=n1 candidate=null
server → client  VOICE_SIGNAL ice    negotiation_id=n1 candidate=null
server → client  VOICE_SIGNAL offer  negotiation_id=n2 sdp=<new remote track>
client → server  VOICE_SIGNAL answer negotiation_id=n2 sdp=<answer>
```

## 6. SDP, ICE, and DTLS profile

The SDP body is opaque to the JSON Schema but not to implementations. v1
requires:

- SDP is UTF-8 text in the standard `application/sdp` form.
- One BUNDLE transport. `a=group:BUNDLE` lists every media section and
  `a=rtcp-mux` is present on each.
- ICE is used for all media. The client offers `a=ice-options:trickle` and may
  include `ice2`.
- DTLS-SRTP protects all RTP and RTCP. Plain RTP is forbidden.
- The client offers `a=setup:actpass`. The server answers `a=setup:active` and
  the client validates the server certificate fingerprint from the answer.
- DTLS 1.2 or newer. SRTP protection profiles include
  `SRTP_AEAD_AES_128_GCM` and `SRTP_AES128_CM_HMAC_SHA1_80`.
- The RTP profile is `UDP/TLS/RTP/SAVPF`.
- `a=mid` values are opaque. Clients and servers MUST use the values from SDP
  and MUST NOT assume fixed values.
- RTCP feedback for audio includes `transport-cc` and `nack`. Video adds `nack`,
  `nack pli`, `ccm fir`, and `goog-remb` or `transport-cc` as negotiated.
- ICE restart uses a new offer with new `ufrag` and `pwd` and a fresh
  `negotiation_id`. The existing session and `voice_session_id` stay valid.
- The SFU may rewrite SSRCs, payload types, and RIDs. Clients MUST use the SDP
  and RTP headers they receive rather than cached values.
- Data channels are not used in v1. `a=application` sections are ignored.

ICE candidate policy:

- Host, server-reflexive, and relay candidates are accepted.
- The server MUST validate candidate syntax and limit candidate counts and
  sizes. It MUST NOT resolve or connect to arbitrary application-layer
  addresses outside the ICE agent.
- ICE-TCP is supported for clients behind restrictive firewalls. It is a
  fallback, not the default.
- A client SHOULD gather relay candidates when TURN is configured and SHOULD
  prefer them only when direct connectivity fails.

### 6.1 Release-candidate validation criteria

The SDP profile above is normative, but the first implementation of each media
stack must prove it interoperates before the stable release. The RC validation
criteria are:

- Pion v4 (nest) and webrtc-rs 0.21 (client) complete an offer/answer with one
  BUNDLE transport, `a=rtcp-mux`, and `a=setup:actpass` / `a=setup:active`.
- The client validates the DTLS fingerprint in the answer and refuses a changed
  certificate mid-session.
- Opus at 48 kHz, mono and stereo, negotiates and carries audio in both
  directions through the SFU.
- Trickle ICE works for host, server-reflexive, and relay candidates, including
  ICE-TCP fallback.
- An ICE restart with a new `ufrag`/`pwd` and `negotiation_id` succeeds without
  ending the voice session.
- A malformed SDP, a malformed candidate, and an unknown session each produce
  the documented `VOICE_SIGNAL` error and the documented `fatal` behavior.
- A move between voice channels ends the old PeerConnection and invalidates the
  old `voice_session_id`.

A failure here is an RC defect report against the protocol or the
implementation, not a reason to silently change the SDP profile.

## 7. Codec policy

### 7.1 Audio

- Opus is the only mandatory v1 audio codec and MUST appear in
  `media.audio_codecs`.
- 48 kHz sample rate, mono or stereo, with 10, 20, 40, or 60 ms frames. The
  server advertises the accepted frame durations in `media.opus.frame_duration_ms`
  and 20 ms is recommended. The SFU does not transcode.
- Recommended maximum bitrate is 64 kbps per participant; the server advertises
  its limit in `media.opus.max_bitrate_bps`.
- In-band FEC is enabled. DTX is optional and is advertised as
  `media.opus.dtx`. The SFU may use DTX to reduce bandwidth when a participant
  is silent.
- Packet loss concealment and the jitter buffer are client responsibilities.
  The server forwards RTP; it does not decode audio.
- AEC, noise suppression, and automatic gain control are client-side. They are
  not part of the wire contract.

### 7.2 Video and screen share

Video is gated by `features.video` and is not required for the first release.

- VP8 and VP9 are the baseline video codecs. H.264 is optional. A nest
  advertises the accepted set in `media.video_codecs`.
- Simulcast uses three spatial layers with RIDs `q` (lowest), `h` (middle), and
  `f` (highest). The SFU selects layers per subscriber and may change them
  without renegotiation.
- Screen share is a separate video track with its own `mid` and RID set. It is
  not a replacement for the camera track.
- A client without `STREAM` MUST NOT publish video or screen tracks.
- Bandwidth estimation and layer selection are server-side. Clients SHOULD
  honor REMB and transport-wide congestion control feedback.

### 7.3 Media policy object

The `media` object in `VoiceSession` tells the client what to negotiate:

- `audio_codecs`: ordered by preference; `opus` is mandatory.
- `video_codecs`: empty when video is unavailable.
- `opus`: sample rate, channels, frame duration, maximum bitrate, DTX, and FEC.
- `max_participants`: the SFU capacity for the channel. A join beyond it
  returns `503 voice_unavailable`.

A client MUST ignore codecs it does not know and choose a common codec. If
there is no common audio codec, the client leaves and reports an error.

## 8. Permissions and moderation

Voice access uses the existing permission bits:

- `VIEW_CHANNEL`: see the channel, its roster, and its voice events.
- `CONNECT`: join a voice or video channel.
- `SPEAK`: publish microphone audio. Without it, the member is listen-only.
- `STREAM`: publish video or screen tracks, or set `self_video`/`self_stream`.
- `MUTE_MEMBERS`: server-mute another member.
- `DEAFEN_MEMBERS`: server-deafen another member.

`MUTE_MEMBERS` is bit 12 and `DEAFEN_MEMBERS` is bit 13. Both are additive to
the v1 bitfield.

Permission changes apply to live sessions immediately:

- Losing `VIEW_CHANNEL` or `CONNECT` ends the session and emits `voice.state`
  with `channel_id` null.
- Losing `SPEAK` stops audio forwarding but keeps the member in the roster as
  listen-only.
- Losing `STREAM` stops video and screen forwarding; the session remains.
- Losing `MUTE_MEMBERS` or `DEAFEN_MEMBERS` prevents further moderator changes
  but does not undo existing server mute or deafen flags. A moderator with the
  remaining bit can clear them.

A member cannot moderate a member whose highest role is at or above their own
unless they are the owner or hold `ADMINISTRATOR`. Server mute and deafen do
not remove the member from the channel.

## 9. Security

- Media is DTLS-SRTP encrypted between each client and the SFU. The SFU can see
  media; it is the nest operator's server. This is the same trust boundary as
  the rest of the nest.
- The client MUST verify the DTLS fingerprint in the answer. It MUST NOT accept
  plain RTP, a missing fingerprint, or a certificate that changes mid-session
  without a new negotiation.
- `voice_session_id`, TURN credentials, and SDP bodies are not bearer
  credentials for the gateway, but they MUST NOT be logged or exposed in
  events. TURN credentials are short-lived and scoped.
- The gateway MUST authorize `VOICE_SIGNAL` against the authenticated user and
  the session owner. A member MUST NOT signal for another member's session.
- The server MUST limit SDP size, candidate count, session count, and signal
  rate before allocating media resources.
- The server MUST NOT fetch URLs from SDP or ICE candidates outside the ICE
  agent. This prevents SSRF through media signaling.
- Clients SHOULD warn that connecting to a nest reveals their IP address to the
  nest and, when TURN is used, to the TURN operator. TURN credentials MUST NOT
  be reused across nests.
- Fixtures MUST NOT contain real TURN credentials, public IP addresses, or
  private keys. The addresses in examples are documentation ranges.

## 10. Failure handling

| Failure | Server behavior | Client behavior |
|---|---|---|
| Join on a text channel | `400 invalid_request` | Do not retry; fix the channel |
| Join without `CONNECT` | `403 forbidden` | Do not retry automatically |
| Join without `SPEAK` | Join succeeds listen-only | Do not publish audio |
| Join without `STREAM` and video requested | `403 forbidden` | Join without video or request permission |
| Voice disabled | `503 voice_unavailable` | Hide voice UI; retry later |
| SFU at capacity | `503 voice_unavailable` | Show a capacity message |
| Session replaced by a move | Old session gets `session_expired` on signaling; `voice.state` null on the old channel | Close the old PeerConnection |
| Gateway connection closes | Session ends; `voice.state` null | Reconnect and join again |
| Nest restarts | All sessions end | Reconnect and join again |
| ICE fails | No special event | Leave and join again, or try relay |
| Server signaling error | `VOICE_SIGNAL` error | Follow `fatal` and the code |

A client MUST NOT spin on a failed join. It SHOULD use exponential backoff for
`503 voice_unavailable` and MUST NOT retry `403` or `404` without a user action.

## 11. Versioning and compatibility

v1 media is additive:

- New optional fields MAY appear in `VoiceSession`, `VoiceState`,
  `VoiceJoinRequest`, `VoiceUpdateRequest`, `VoiceModerationRequest`,
  `VoiceRoster`, ICE servers, and media policy. Clients ignore unknown fields.
- New audio or video codec names MAY appear in `media.audio_codecs` and
  `media.video_codecs`. Clients ignore codecs they do not support and choose a
  common one.
- New `VOICE_SIGNAL` error codes MAY appear. Clients use `fatal` and treat
  unknown codes accordingly.
- New `VOICE_SIGNAL` types are not additive for old clients. A new type
  requires a new capability and MUST NOT be sent to a client that did not
  advertise it. Removing or renaming an existing type, field, or meaning
  requires a new gateway version.
- A client advertises `media.v1` in `IDENTIFY.capabilities` when it implements
  this document. A server MUST NOT send a media extension that the client did
  not advertise.
- The `VOICE_STATE` gateway op is not part of v1. Adding it later would be a
  new opcode and would not remove the REST contract.
- Feature flags are additive. An absent `voice` or `video` flag inherits
  `media`; a false value disables the surface.

The current release candidate is `1.0.0-rc.2`; its tag includes this document.
The earlier `1.0.0-rc.1` and `spec-v1.0.0-draft` tags remain immutable historical snapshots. Downstream repositories
vendor a pinned release snapshot and record its manifest hash and source
commit. See [`compatibility.md`](compatibility.md) and
[`adoption.md`](adoption.md).
