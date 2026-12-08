# ADR 0006 — Gateway sequence numbers, heartbeat, and resume

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

A desktop client can lose its WebSocket connection while events continue. It
must recover without duplicating or silently dropping state changes, and the
server must detect dead connections.

## Decision

- Each authenticated user has a monotonic event sequence starting at `1`.
  Sequence numbers are never reused.
- `DISPATCH` messages are sequenced and replayable. `HEARTBEAT` and
  `VOICE_SIGNAL` are not sequenced and are not replayed.
- The gateway sends `HELLO`, the client sends `IDENTIFY`, and the gateway sends
  `READY`. A resume token travels in `IDENTIFY.d.resume_token`; acceptance is
  `READY.d.resumed`.
- A rejected resume is a normal `READY` with `resumed` false, a fresh token, and
  the current `last_seq`; there is no `INVALID_SESSION` opcode.
- Heartbeats carry `seq` and/or `ack_seq`. A missed acknowledgement closes with
  `4008`. Duplicate opcodes such as `RESUME`, `RESUMED`, and `HEARTBEAT_ACK` are
  not part of v1.
- Resume retains events for at least five minutes or the advertised
  `resume_window_ms`, whichever is greater. If the server cannot replay from the
  acknowledgement point, it returns `resumed` false rather than a partial
  replay.

## Consequences

- The client can rebuild state after a reconnect and detect gaps.
- The server must retain a bounded replay buffer per user.
- A sequence is per user, not global; clients never compare sequences across
  users.
- Resume failure is recoverable through REST refetch, not a fatal error.

## References

- [Gateway](../gateway.md)
- [Gateway events](../events.md)
- [Gateway dispatch schema](../../schemas/gateway/dispatch.yaml)
- [Gateway ready schema](../../schemas/gateway/ready.yaml)
