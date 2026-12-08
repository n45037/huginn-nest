# Gateway

Status: draft, gateway v1. This document defines the WebSocket lifecycle,
heartbeat, resume, and close-code behavior that the AsyncAPI document cannot
express. Schemas live in `../schemas/gateway/`, the dispatch event catalog lives
in [`events.md`](events.md), and shared behavior lives in `conventions.md`.

All tokens, IDs, and hostnames in examples are test-only values.

## 1. Endpoint and transport

- The gateway is a WSS endpoint. `GET /.well-known/huginn` advertises its URL in
  `gateway.url` and its supported versions in `gateway.versions`.
- The v1 path is `/gateway/v1`. Plain WS is permitted only for loopback
  development.
- Every frame is one UTF-8 JSON text frame containing exactly one message.
  Binary frames are not used in v1.
- A message larger than `d.max_payload_bytes` from `HELLO` closes the
  connection with code `1009`. The default is 1 MiB.
- Authentication happens only in `IDENTIFY`. Tokens MUST NOT appear in the
  WebSocket URL, subprotocol, cookies, or handshake headers.
- Unknown JSON fields are ignored. Unknown server opcodes are ignored by
  clients, except that clients must continue answering `HEARTBEAT`. Unknown
  client opcodes close the connection with `4000`.

Message types:

| Op | Direction | Schema | Purpose |
|---|---|---|---|
| `HELLO` | gateway to client | `../schemas/gateway/hello.yaml` | Version, limits, heartbeat policy, resume window |
| `IDENTIFY` | client to gateway | `../schemas/gateway/identify.yaml` | Access token, version selection, optional resume |
| `READY` | gateway to client | `../schemas/gateway/ready.yaml` | Authenticated user and resume state |
| `HEARTBEAT` | both | `../schemas/gateway/heartbeat.yaml` | Liveness and sequence acknowledgement |
| `VOICE_SIGNAL` | both | `../schemas/gateway/voice-signal.yaml` | SDP offers and answers, trickle ICE, and signaling errors |
| `DISPATCH` | gateway to client | `../schemas/gateway/dispatch.yaml` | Sequenced event envelope |

### 1.1 Opcode decisions

The P01 lifecycle is the canonical v1 handshake. The earlier design sketch in
the master plan listed separate `RESUME`, `RESUMED`, `HEARTBEAT_ACK`, and
`INVALID_SESSION` opcodes. v1 does **not** define them, because the shipped
flow already covers each case without a second mechanism:

- Resume is `IDENTIFY.d.resume_token`; acceptance is `READY.d.resumed`.
- Heartbeat acknowledgement is a client `HEARTBEAT` with `ack_seq`.
- A rejected resume returns `READY` with `resumed` false, not
  `INVALID_SESSION`.
- A failed session closes with `4001`, `4002`, `4003`, `4008`, or `4010` as
  appropriate.

Adding duplicate opcodes later would be additive, but implementations MUST NOT
invent them before this document defines them. The event catalog is in
[`events.md`](events.md).

Voice state changes follow the same rule. v1 does **not** define a client
`VOICE_STATE` gateway op: joining, updating, and leaving a voice channel are
REST operations on `/api/v1/channels/{channel_id}/voice`, and the server fans
out the P03 `voice.state` dispatch. `VOICE_SIGNAL` carries only SDP and ICE; it
does not change roster state. The earlier master-plan sketch listed a
bidirectional `VOICE_STATE` op; it is not part of v1 because it would duplicate
the REST mutation and the dispatch. See [`media.md`](media.md).

## 2. Connection lifecycle

1. The client opens the WSS connection. It sends nothing until `HELLO` arrives.
2. The gateway MUST send `HELLO` within 5 seconds of the connection opening.
3. The client MUST send `IDENTIFY` within 10 seconds of receiving `HELLO`.
   Missing `IDENTIFY` closes the connection with `4004`.
4. The gateway validates the access token, the selected version, and the
   optional resume token.
5. On success the gateway sends `READY` and starts the heartbeat loop.
6. On failure the gateway closes the connection with `4001` for an unsupported
   version or `4002` for an unusable token. `4003` is used for an authenticated
   user who is not permitted to connect.
7. After `READY`, the gateway sends `DISPATCH` messages in sequence order and
   `HEARTBEAT` messages at the negotiated interval. The client sends
   `HEARTBEAT` acknowledgements and, while it has an active voice session,
   `VOICE_SIGNAL` frames. It sends nothing else in v1.

The client MUST close with `1000` if it cannot support the version advertised
in `HELLO`. It SHOULD show an upgrade requirement and MUST NOT retry in a tight
loop.

## 3. HELLO

`HELLO` advertises:

- `gateway_version`: the gateway's preferred version. The client selects an
  exact value in `IDENTIFY`.
- `heartbeat_interval_ms` and `heartbeat_timeout_ms`: the heartbeat schedule.
- `max_payload_bytes`: the largest accepted JSON text frame.
- `resume_window_ms`: how long a resume token remains usable. Zero means resume
  is not supported.
- `server_time`: the gateway's RFC 3339 time, used only for diagnostics and
  coarse clock-skew detection.

A client MUST NOT assume the values are stable across connections. It reads
them from each `HELLO`.

## 4. IDENTIFY

`IDENTIFY` selects a version and presents the REST access token:

```json
{
  "op": "IDENTIFY",
  "d": {
    "token": "<access_token>",
    "gateway_version": "1",
    "capabilities": ["media.v1"]
  }
}
```

- `token` is the same opaque bearer token used for REST. It MUST be kept in
  memory and MUST NOT be logged.
- `gateway_version` is the highest version the client supports that the
  gateway advertised. The gateway MUST reject a version it did not advertise
  with `4001`.
- `capabilities` is advisory. The gateway ignores unknown values and MUST NOT
  reject a connection because of one.
- `resume_token`, when present, requests replay of missed events. See sections
  7 and 9.

The gateway MUST validate the token before sending `READY`. An expired or
revoked token closes with `4002`. A token revoked while the session is live
closes with `4010`.

## 5. READY

`READY` confirms the session:

- `user` is the authenticated user summary.
- `gateway_version` is the negotiated version.
- `session_id` is an opaque identifier for this connection. It is for logs and
  diagnostics only; it is not a credential and is not used for resume.
- The heartbeat interval, heartbeat timeout, and payload limit from `HELLO`
  remain fixed for the connection.
- `last_seq` is the highest sequence applied to this user when `READY` was
  produced. A new user starts at `0`.
- `resume_token` and `resume_expires_at` describe the resume window.
- `resumed` is true only when the supplied resume token was accepted.

The gateway MUST send `READY` before any `DISPATCH`. The access token's
expiry does not by itself close a live session; revocation does. Clients refresh
REST tokens independently and do not re-`IDENTIFY` on the same connection.

## 6. HEARTBEAT

The gateway sends:

```json
{ "op": "HEARTBEAT", "d": { "seq": 42 } }
```

The client responds within `heartbeat_timeout_ms`:

```json
{ "op": "HEARTBEAT", "d": { "ack_seq": 42 } }
```

- `seq` is the latest sequence the gateway has applied to the user.
- `ack_seq` is the highest sequence the client has processed. It is `0` before
  the first event.
- A client MAY send `HEARTBEAT` with `ack_seq` at any time, at most once per
  second. It MUST NOT send a lower `ack_seq` than it previously sent; the
  gateway ignores regressions.
- A client MUST acknowledge after persisting or processing the event, not on
  receipt. The acknowledgement defines the resume point.
- The gateway MUST close with `4008` when no valid acknowledgement arrives
  within `heartbeat_timeout_ms` after a heartbeat.
- Heartbeats are not dispatched events, do not consume sequence numbers, and do
  not count toward application rate limits.

## 7. DISPATCH and sequence numbers

Each `DISPATCH` carries one event:

```json
{
  "op": "DISPATCH",
  "seq": 42,
  "d": {
    "event": "message.create",
    "data": {}
  }
}
```

- `seq` starts at `1` for a user stream and increases by exactly one per
  dispatched event. It never resets, is never reused, and is scoped to one user
  within one nest.
- The gateway MUST send dispatched events in increasing `seq` order.
- The gateway MAY send `HEARTBEAT` between `DISPATCH` messages at any time.
- A client MUST process events in `seq` order and MUST ignore duplicates.
- A client that sees a gap (the next `seq` is greater than expected) missed
  events. It MUST NOT apply later events blindly; it reconnects with its resume
  token or refetches state through REST.
- `d.event` is a namespaced event type. Event payloads are added by their own
  changes; a client MUST ignore an event whose type it does not know and MUST
  still advance its processed sequence.
- `d.data` is an object whose shape is defined by the event type.

The envelope is open: clients MUST ignore an event type they do not know and
MUST still advance their processed sequence. Known event names, payloads,
audiences, and retention-prune semantics are defined in
[`events.md`](events.md). A new event type is an additive v1 change.

## 8. VOICE_SIGNAL

`VOICE_SIGNAL` carries WebRTC signaling for an active voice session:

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

- It is not a dispatch. It does not consume a sequence number, is not stored in
  the resume buffer, and is not replayed.
- The client sends `offer`, `answer`, and `ice`. The server sends `offer`,
  `answer`, `ice`, and `error`. A client MUST NOT send `error`.
- `voice_session_id` identifies an active session owned by the authenticated
  user. An unknown, expired, or foreign session produces a fatal error.
- `negotiation_id` is an opaque string chosen by the offerer, unique per offer,
  and echoed in the answer. Offers and answers require it. ICE candidates carry
  the negotiation they belong to.
- Offers and answers carry `sdp`. ICE frames carry a `candidate` object or
  `candidate: null` for end-of-candidates. Errors carry `code`, `message`, and
  `fatal`.
- The client is the polite peer and the server is the impolite peer. The
  rollback and glare rules are in [`media.md`](media.md).
- A malformed frame or an unknown `type` closes the connection with `4000`.
  Excessive signaling produces a non-fatal `rate_limited` error and can close
  the connection with `4009`.
- `VOICE_SIGNAL` is gated by the `media` and `voice` feature flags and the
  `media.v1` capability. A server MUST NOT send media extensions to a client
  that did not advertise the capability. A client MUST NOT send
  `VOICE_SIGNAL` before a successful voice join.
- The payload schema is `../schemas/gateway/voice-signal.yaml`. The complete
  media contract, including SDP, ICE, DTLS, codec policy, permissions, and
  failure handling, is in [`media.md`](media.md).

## 9. Resume and reconnect

`READY` issues a fresh `resume_token` on every connection. The token is opaque,
bound to the user and nest, expires after `resume_window_ms`, and is sensitive.
Issuing a new token invalidates the previous one.

To resume:

1. Reconnect and complete `HELLO`.
2. Send `IDENTIFY` with the last `resume_token`.
3. If accepted, `READY.resumed` is true and the gateway replays every
   `DISPATCH` after the last acknowledged sequence through `last_seq`, then
   continues live. Replayed messages keep their original `seq`.
4. If the token is expired, unknown, or no longer replayable, the gateway still
   authenticates normally, returns `READY.resumed` false with a new token, and
   starts at the current `last_seq`. The client discards cached gateway state
   and refetches through REST. A failed resume is never reported with a separate
   error opcode; `READY.resumed` false is the complete signal.

The gateway MUST retain resumable events for at least 5 minutes; the exact
window is advertised in `HELLO.resume_window_ms`. A resume MUST NOT skip or
renumber events. If the gateway cannot honor the acknowledgement point, it
MUST return `resumed` false rather than a partial replay.

Clients reconnect with exponential backoff and jitter, starting at 1 second and
capping at 60 seconds. A resume attempt uses the latest token. After a
`resumed` false `READY`, the client resets pagination and state that depends on
missed events.

## 10. Close codes

The canonical close-code catalog, including standard WebSocket codes and
application codes `4000`–`4011`, is in [`errors.md`](errors.md). The lifecycle
rules above define when each code is used; this section only records the
handling rule.

Close reasons are human-readable UTF-8 strings of at most 123 bytes. They are
diagnostic only and are not a stable API. Unknown `4xxx` codes are treated as
non-retryable until the client has re-authenticated or upgraded.

## 11. Limits and security

- One connection carries exactly one authenticated user.
- The gateway enforces per-user message and event limits. Exceeding them closes
  with `4009`; clients back off.
- The gateway MUST validate the token before `READY` and MUST NOT trust client
  supplied user IDs, sequence numbers, or event types.
- Access tokens and resume tokens MUST NOT be logged or included in error
  strings. Resume tokens are bearer credentials for replaying private events.
- The gateway MUST NOT send an event to a user who is no longer authorized to
  receive it, even during replay.
- `VOICE_SIGNAL` is rate-limited per session. The server MUST cap SDP size,
  candidate count, and signal rate before allocating media resources, and MUST
  NOT queue unbounded signaling for a slow client. Limits and failure handling
  are in [`media.md`](media.md).
- Voice signaling MUST NOT be used to authorize a session or to change roster
  state. Those are REST and `voice.state` responsibilities.
- Servers SHOULD use TLS session resumption and compression only where they do
  not create a compression side channel for secrets.

## 12. Version negotiation

Gateway versions are positive integer strings. The gateway advertises its
preferred version in `HELLO` and all versions in the discovery document. The
client picks one and sends it in `IDENTIFY`.

v1 is additive-only:

- New server opcodes MAY appear. Clients ignore unknown ones.
- New optional fields MAY appear in any message. Clients ignore unknown ones.
- New event types MAY appear in `DISPATCH`. Clients ignore unknown ones but
  still advance their sequence.
- `VOICE_SIGNAL` is additive to the v1 opcode set but feature-gated. A client
  sends it only after a successful voice join and only when the nest advertises
  the media feature and the client advertised `media.v1`. A server MUST NOT send
  a media extension to a client that did not advertise it. New signal types are
  not additive for old clients; they require a new capability.
- New required client fields are breaking and require a new gateway version.
- Removing or renaming an opcode, field, event, or close code requires a new
  gateway version.
