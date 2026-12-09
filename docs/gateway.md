# Gateway — Huginn Nest

Status: N04 lifecycle plus N05 message, N06 member, N07 role/permission,
N08 attachment/reaction, and N09 retention dispatches, pinned to
`huginn-protocol` `1.0.0-rc.2`.
Normative sources: `spec/docs/gateway.md`, `spec/docs/events.md`,
`spec/docs/errors.md`, `spec/asyncapi/gateway.v1.yaml`, and the JSON Schemas in
`spec/schemas/gateway/`.

## Endpoint and transport

- URL: `wss://<nest-host>/gateway/v1`.
- The well-known document advertises `gateway.versions: ["1"]` and the URL.
- Plain `ws://` is for loopback development only.
- Every frame is one UTF-8 JSON text frame. Binary frames close with `1003`.
- Authentication happens only in `IDENTIFY`; tokens are never accepted from the
  URL, query, cookies, or handshake headers.
- The default maximum text frame is 1 MiB (`max_payload_bytes`); larger frames
  close with `1009`.
- Non-WebSocket requests to `/gateway/v1` receive `400 invalid_request`.

The contributing Fibers v3 WebSocket adapter owns the upgrade. The gateway
handler has its own panic recovery and close frame handling.

## Message set

| Op | Direction | Purpose |
|---|---|---|
| `HELLO` | gateway → client | Version, heartbeat policy, payload limit, resume window, server time |
| `IDENTIFY` | client → gateway | Access token, version, capabilities, optional resume token |
| `READY` | gateway → client | Authenticated user, session ID, resume state, `last_seq` |
| `HEARTBEAT` | both | Server sequence beacon and client acknowledgement |
| `DISPATCH` | gateway → client | Sequenced event envelope |
| `VOICE_SIGNAL` | both | WebRTC SDP, trickle ICE, and signaling errors for an active voice session |

v1 does **not** define `RESUME`, `RESUMED`, `HEARTBEAT_ACK`,
`INVALID_SESSION`, or `VOICE_STATE`.

`VOICE_SIGNAL` is accepted only when the connection advertised `media.v1` in
`IDENTIFY` and the nest has voice enabled. It does not consume a sequence
number and is never replayed. Malformed frames close `4000`; sustained
signaling abuse closes `4009`; runtime SDP/ICE failures arrive in-band with the
pinned `VOICE_SIGNAL` error catalog. See `docs/voice.md`.

## Lifecycle

1. The client opens the socket and waits.
2. The gateway sends `HELLO` immediately (within 5 seconds).
3. The client sends `IDENTIFY` within 10 seconds (configurable to a shorter
   timeout, never longer). Missing `IDENTIFY` closes `4004`.
4. The gateway validates the token, version, and optional resume token.
5. On success it sends `READY` and starts the heartbeat loop.
6. The client sends `HEARTBEAT` acknowledgements and, while it has an active
   voice session, `VOICE_SIGNAL` frames. Nothing else is accepted.

`IDENTIFY.d.capabilities` is advisory; unknown values are ignored. Unknown JSON
fields are ignored. Unknown client opcodes close `4000`.

## HELLO

```json
{
  "op": "HELLO",
  "d": {
    "gateway_version": "1",
    "heartbeat_interval_ms": 30000,
    "heartbeat_timeout_ms": 10000,
    "max_payload_bytes": 1048576,
    "resume_window_ms": 300000,
    "server_time": "2026-12-08T12:00:00.000Z"
  }
}
```

Values are fixed for the connection. Clients must read them on every connect.

## READY

```json
{
  "op": "READY",
  "d": {
    "gateway_version": "1",
    "session_id": "gws_01ARZ3NDEKTSV4RRFFQ69G5FAV",
    "resumed": false,
    "resume_token": "test-only-resume-token-0001",
    "resume_expires_at": "2026-12-08T12:05:00.000Z",
    "heartbeat_interval_ms": 30000,
    "heartbeat_timeout_ms": 10000,
    "last_seq": 0,
    "user": {
      "id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "display_name": "Ada",
      "avatar_url": null,
      "created_at": "2026-12-08T12:00:00.000Z"
    }
  }
}
```

- `session_id` is opaque, diagnostic only, and not a credential.
- `last_seq` is the highest sequence applied to this user when `READY` was
  produced. Presence events, and on a fresh session the user's own `member.add`,
  may follow immediately with higher sequences.
- `resume_token` is fresh on every connection and single-use.
- Access-token expiry does not close a live session. Revocation and bans do.

## Heartbeats

Every `heartbeat_interval_ms` the gateway sends:

```json
{ "op": "HEARTBEAT", "d": { "seq": 42 } }
```

The client must answer within `heartbeat_timeout_ms`:

```json
{ "op": "HEARTBEAT", "d": { "ack_seq": 42 } }
```

- A client may send an acknowledgement at most once per second; faster traffic
  closes `4009`.
- A lower `ack_seq` than previously sent is ignored.
- Missing acknowledgement after a server heartbeat closes `4008`.
- Heartbeats consume no sequence number and are not replayed.
- On each heartbeat the gateway re-checks the session. A revoked family closes
  `4010`; a banned user closes `4003`. A database failure closes `1011`.

## Dispatch, sequence, and resume

- Each user has a monotonic stream starting at `1`. Events are delivered in
  increasing order; different users can have different sequence numbers for the
  same mutation.
- Resume tokens are random, bound to the user and connection, hashed in memory,
  and expire after `resume_window_ms` (minimum 5 minutes).
- `IDENTIFY.d.resume_token` consumes the token. If replay is possible,
  `READY.resumed` is true and every buffered `DISPATCH` after the last
  acknowledged sequence is sent with its original sequence. Channel-scoped
  events are re-checked against the member's current `VIEW_CHANNEL` set before
  replay, so losing access also suppresses buffered message events.
- An expired, unknown, consumed, or unreplayable token produces a normal
  `READY` with `resumed: false`, a new token, and the current `last_seq`. The
  client discards cached gateway state and refetches through REST.
- The replay buffer keeps at least 5 minutes and is capped at 1024 events per
  user. If an acknowledgement point is older than the buffer, resume is refused
  rather than partially replayed.
- A resume token is single-use. Issuing a new one invalidates the previous token
  for that connection.
- Delivery is at-least-once; duplicates are expected after reconnect.

Sequence and resume state are in memory. A process restart loses them; every
client gets `resumed: false` and must refetch. Persisting sequences across
restarts is a recorded follow-up gap.

## Presence

The first event source in N04 is `presence.update`:

```json
{
  "op": "DISPATCH",
  "seq": 1,
  "d": {
    "event": "presence.update",
    "data": { "user_id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV", "status": "online" }
  }
}
```

- Presence is per user, not per connection: online while any device is
  connected, offline after the last one closes.
- Statuses currently emitted are `online` and `offline`. Idle/dnd inputs are not
  part of gateway v1; the values remain open for future additions.
- After `READY`, the gateway sends an online `presence.update` for each currently
  online member. Missing members are implicitly offline.
- Presence is nest-scoped, consumes sequence numbers, is replayable, and is
  advisory only. Never use it for authorization.
- Message events are channel-scoped by the protocol. N07 delivers them only to
  streams that currently hold `VIEW_CHANNEL`, at live publish and at replay.
  Members who cannot view the channel receive neither the channel nor its
  events.

N05 adds `message.create`, `message.update`, and `message.delete` dispatches
from the message REST handlers. N06 adds `member.add` and `member.update`; N07
adds role events; N08 adds `reaction.add` and `reaction.remove`; N09 adds
`messages.pruned`; N10 adds channel-scoped `voice.state` and `voice.speaking`;
N14 adds `room.*`, `channel.*`, and `typing.start`. Room events are nest-scoped;
channel and typing events are channel-scoped. `member.remove` remains defined
but unproduced until a removal flow exists.

## Reaction events

`reaction.add` and `reaction.remove` are channel-scoped:

```json
{
  "op": "DISPATCH",
  "seq": 9,
  "d": {
    "event": "reaction.add",
    "data": {
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "message_id": "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "user_id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "emoji": "👍",
      "count": 2
    }
  }
}
```

- Events are emitted only when the reaction set actually changed.
- `count` is the total after the change and may be `0` after a removal.
- Recipients set `me` for that emoji when `user_id` is their own ID.
- A message delete emits no separate reaction events; the message delete covers
  them.
- Attachment changes travel inside message events; there is no standalone
  attachment event.

## Retention events

`messages.pruned` is channel-scoped and emitted at most once per affected
channel per eviction batch:

```json
{
  "op": "DISPATCH",
  "seq": 12,
  "d": {
    "event": "messages.pruned",
    "data": {
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "before_message_id": "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "deleted_count": 3
    }
  }
}
```

- `before_message_id` is the oldest surviving message in the channel after the
  batch, or `null` when the channel is empty. Clients delete cached messages
  older than that boundary; `null` clears the channel cache.
- `deleted_count` is at least 1; no event is emitted for an empty batch.
- Events are published by the retention worker after the eviction transaction
  commits, through the same `VIEW_CHANNEL` audience and replay checks as other
  channel events.
- The planning label `MESSAGES_PRUNED` is not a wire event name.
- No events are emitted while retention is disabled. See `docs/retention.md`.

## Member events

`member.add` and `member.update` are nest-scoped and carry the same `Member`
object as `GET /api/v1/nest/members/{user_id}`:

```json
{
  "op": "DISPATCH",
  "seq": 7,
  "d": { "event": "member.add", "data": { "...Member..." } }
}
```

- `member.add` is published after a committed registration. A user who has never
  opened a gateway connection has no buffered stream; instead, a non-resumed
  `READY` is followed by their own `member.add`.
- `member.update` is published after a committed nickname change with the full
  replacement object. Role, timeout, and profile changes in N07 use the same
  event.
- Resumed sessions do not receive a fresh self `member.add`; the original may
  still appear in replay if it is still buffered.
- `member.remove` is defined by the protocol but has no trigger until a future
  moderation surface. It is not emitted today.
- Member events carry display names and avatars, never public keys or private
  state.

## Role events

`role.create`, `role.update`, and `role.delete` are nest-scoped:

- `role.create` and `role.update` carry the same `Role` object as REST.
- `role.delete` carries `{role_id}`. Clients remove the role from cached members;
  the server deletes assignments atomically.
- The default `@everyone` role cannot be deleted; no `role.delete` is emitted for
  it.
- Role changes take effect on the next request and at the next event audience
  check. The resolver cache is invalidated before the dispatch is published.
- There is no `member.update` when a role is assigned through the local operator
  CLI, because the CLI runs outside the server process. Clients refetch members
  or reconnect.

## Close codes

| Code | Meaning |
|---|---|
| `1000` | Normal closure |
| `1003` | Binary frame (text only) |
| `1009` | Payload too large |
| `1011` | Internal error |
| `4000` | Invalid payload, unknown opcode, voice unavailable |
| `4001` | Unsupported gateway version |
| `4002` | Missing, invalid, expired, or revoked token at `IDENTIFY` |
| `4003` | Authenticated but forbidden/banned |
| `4004` | `IDENTIFY` timeout |
| `4008` | Heartbeat timeout |
| `4009` | Client heartbeat rate limit or send-queue backpressure |
| `4010` | Live session revoked |
| `4011` | Gateway shutting down |

Close reasons are short diagnostics, never stable API.

## Configuration

```toml
[gateway]
heartbeat_interval = "30s"   # >= 1s
heartbeat_timeout = "10s"    # >= 1s, <= heartbeat_interval
identify_timeout = "10s"     # <= 10s
resume_window = "5m"         # >= 5m
max_payload_bytes = 1048576  # 1024..16777216
connection_rate_per_minute = 60 # 0 disables
```

Environment equivalents:

```text
HUGINN_GATEWAY_HEARTBEAT_INTERVAL
HUGINN_GATEWAY_HEARTBEAT_TIMEOUT
HUGINN_GATEWAY_IDENTIFY_TIMEOUT
HUGINN_GATEWAY_RESUME_WINDOW
HUGINN_GATEWAY_MAX_PAYLOAD_BYTES
HUGINN_GATEWAY_CONNECTION_RATE_PER_MINUTE
```

## Limits and security

- One connection carries one authenticated user.
- Handshakes are limited per direct source address (`429 rate_limited`,
  `Retry-After`); behind a proxy all clients share the proxy's bucket.
- The per-session outbound queue is bounded; a client that does not read is
  closed with `4009`.
- Write deadlines bound stalled peers.
- Tokens and resume tokens are never logged. Only session IDs, request IDs, and
  event names appear in gateway diagnostics.
- Authorization is still enforced on REST. N05 authorizes channel-scoped
  events at enqueue and replay time; N09 eviction events use the same audience
  check. N04 only publishes nest-scoped presence.
- Origin checking is currently permissive because the desktop client is not a
  browser. A web client deployment must add an origin allowlist at the proxy or
  in the WebSocket adapter.
- Compression is disabled by default.

## Shutdown

`Hub.Shutdown` closes every session with `4011`, waits for handlers, and is
called on SIGTERM and again after the HTTP listener returns, before SQLite
closes.
