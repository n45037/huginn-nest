# ADR 0009 — REST voice state plus VOICE_SIGNAL signaling

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Voice needs two different kinds of state: a durable roster that clients list
and render, and low-latency SDP/ICE signaling that must not be sequenced or
persisted. A gateway `VOICE_STATE` opcode would duplicate the REST mutation and
create a second source of truth.

## Decision

- Joining, updating, leaving, and moderator changes are REST operations under
  `/api/v1/channels/{channel_id}/voice`.
- The server fans out roster changes as the `voice.state` dispatch.
- SDP offers and answers, trickle ICE, and signaling errors use the
  `VOICE_SIGNAL` gateway operation.
- `VOICE_SIGNAL` consumes no sequence number, is never replayed by resume, and
  must not be queued without bound. It mutates no roster state.
- The client is the polite peer and the server is impolite in perfect
  negotiation. v1 servers set `VoiceSession.polite` to true and clients honor
  the field.
- Voice is gated by `features.media`, `features.voice`, and the `media.v1`
  capability. Video and screen tracks are gated by `features.video` and are not
  required for the first public release.
- A member has at most one voice session per nest in v1. Joining another
  channel moves the member and invalidates the old `voice_session_id`.

## Consequences

- REST is the source of truth for who is in voice; the gateway only carries
  signaling.
- No `VOICE_STATE` opcode exists in v1. Adding one later would be a new opcode,
  not a replacement.
- Signaling errors travel in-band and use `fatal` to distinguish recoverable
  from terminal failures.
- TURN credentials and SDP bodies are sensitive and must not appear in
  dispatches, logs, or fixtures with real values.

## References

- [Media](../media.md)
- [Gateway](../gateway.md)
- [Errors](../errors.md)
- [Voice session schema](../../schemas/nest/voice-session.yaml)
- [VOICE_SIGNAL schema](../../schemas/gateway/voice-signal.yaml)
