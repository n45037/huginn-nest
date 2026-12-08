# N04 — Gateway

Status: complete
Goal: serve the v1 WebSocket gateway: HELLO/IDENTIFY/READY, heartbeats,
sequenced dispatch with resume replay, presence, backpressure, and graceful
shutdown.
Prerequisites: N03 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/gateway.md`, `spec/docs/events.md`, and the gateway schemas in
`spec/schemas/gateway/`.

## Scope notes

- v1 has no separate RESUME, RESUMED, HEARTBEAT_ACK, INVALID_SESSION, or
  VOICE_STATE opcodes. Resume is `IDENTIFY.d.resume_token`; acceptance is
  `READY.d.resumed`.
- Voice signaling is N10/N11. `VOICE_SIGNAL` is rejected with `4000` until media
  exists because the `media`/`voice` features are false.
- Room/channel REST mutations do not yet publish dispatches. Presence is the
  first real event source; the hub API is ready for N05's message events.
- Sequence and resume state are in-memory in N04. A process restart rejects
  resume and resets streams; clients refetch through REST. Persisting sequence
  state is recorded as a follow-up gap.

## Tasks (5 max)

- [x] **Task 1 — Gateway config, hub, and handshake.**
  - Add `internal/gateway` with Hub/Session, version negotiation, close-code constants, HELLO/IDENTIFY/READY wire types, and server timestamps.
  - Add `[gateway]` config: heartbeat interval/timeout, identify timeout (≤10s), resume window (≥5m), and max payload (≥1024); TOML + `HUGINN_GATEWAY_*` overrides.
  - Enforce payload limits, text frames, unknown opcodes, identify timeout (`4004`), unsupported version (`4001`), invalid token (`4002`), and forbidden users (`4003`).
  - Tests: HELLO fields, READY shape, version/token failures, identify timeout, unknown opcode.

- [x] **Task 2 — Heartbeats, revocation checks, and shutdown.**
  - Send server HEARTBEAT with the latest `seq`; accept client `ack_seq` at most once per second, ignore regressions, and close with `4008` after a missed ack.
  - Re-check the auth session on each heartbeat without enforcing access-token expiry; close revoked sessions with `4010` and banned users with `4003`.
  - Bound per-session send queues, enforce write deadlines, and close slow clients with `4009`.
  - Add `Hub.Shutdown` closing sessions with `4011`; wire it to process shutdown before the database closes.
  - Tests: heartbeat timeout, heartbeat rate limit, shutdown close code, race coverage.

- [x] **Task 3 — Dispatch, sequence numbers, resume, and presence.**
  - Implement per-user monotonic sequences starting at 1, ordered dispatch envelopes, and a bounded time-based replay buffer (at least 5 minutes).
  - Issue opaque single-use resume tokens, bind them to user/session, store only hashes, and replay events after the last acknowledged sequence.
  - Reject expired/unknown/unreplayable resumes with `READY.resumed=false`, a fresh token, and the current `last_seq`.
  - Track presence per user across connections and dispatch `presence.update` online/offline plus online snapshots after READY.
  - Tests: dispatch sequencing, resume replay, single-use tokens, two-user presence.

- [x] **Task 4 — Fiber route and runtime wiring.**
  - Add the `/gateway/v1` WebSocket route using the Fiber v3 contrib WebSocket adapter, with a panic recover handler.
  - Create the hub in `cmd/nest`, pass it to HTTP options, and close it on SIGTERM or listener failure.
  - Keep the advertised `gateway.url` and `gateway.versions` consistent with the route and version.
  - Tests: real Fiber listener plus a real authenticated WebSocket client.

- [x] **Task 5 — Docs and hand-off.**
  - Document the lifecycle, heartbeat, resume, presence, close codes, config, limits, and restart limitations in `docs/gateway.md`; update architecture/security/deployment/README/PLAN.
  - Run `make check`, `go test -race ./...`, `make spec-check`, Docker build/start, and a real-binary smoke check.
  - Update `docs/PROGRESS.md` with the complete hand-off and stop at the N04 boundary.

## Acceptance criteria

- A client receives HELLO, sends IDENTIFY, and receives READY in the protocol order.
- Missing IDENTIFY closes 4004; unsupported version 4001; invalid/expired/revoked token 4002; banned 4003; missed heartbeat 4008; rate limit/backpressure 4009; live revocation 4010; shutdown 4011.
- Dispatch sequences are strictly increasing per user and replay preserves original sequence numbers.
- Resume tokens are single-use, hashed in memory, and expire with the advertised window.
- Presence is per user, online while any device is connected, offline after the last closes.
- Graceful shutdown closes gateway sessions before the database is closed.
- Every new source file carries the AGPL header.
- `make check` and `go test -race ./...` are green.

## Verification

```bash
make check
go test -race ./...
make spec-check
git diff --check
```

Results on 2026-12-08:

- `make check`: green.
- `go test -race ./...`: green.
- `make spec-check`: contract check passed, manifest verified.
- Docker image built and started healthy.
- Real-binary smoke test: authenticated WebSocket HELLO → READY → presence dispatch.

## Stop rule

Do not start N05. Update `docs/PROGRESS.md` with a complete hand-off and stop.
