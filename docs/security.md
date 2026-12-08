# Security — Huginn Nest

The nest stores a community's identity, messages, attachments, and moderation
state. Every request body, header, filename, and WebSocket payload is untrusted.
This document records the security invariants; later chunks add the controls
they describe.

## Threat model

- An attacker impersonates a user, steals or replays tokens, or escalates
  permissions.
- An attacker floods auth, message sends, uploads, invites, or gateway
  connections.
- An attacker injects SQL, path traversal, malicious uploads, or oversized
  payloads.
- An attacker exfiltrates the nest private key, tokens, or message history from
  files, logs, or backups.
- An operator misconfigures TLS, exposes the data directory, or ships default
  credentials.

Non-goals for v1: end-to-end encryption, federation, direct messages, and
protecting a fully compromised host.

## Identity and authentication (N02)

- Ed25519 challenge-response over canonical bytes defined by the protocol.
- Short-lived JWT access tokens and rotating refresh tokens.
- Refresh tokens are hashed at rest, rotated on use, and revoked on logout.
- Challenges are single-use, expiring, and stored as hashes.
- Rate-limit and back off failed authentication.
- The nest private key signs its own identity and flock listings; user keys are
  never accepted as the nest key.

## Authorization

- Resolve permissions in exactly one package and enforce them at the HTTP
  handler and gateway dispatch boundary.
- Never trust client-side permission checks or hidden UI.
- Every protected route and every gateway dispatch checks authentication and
  permissions before touching the store.
- Moderation actions write an audit log.

## Database and files

- Use parameterized SQL only; never concatenate user input.
- The data directory is 0700. The database, WAL/SHM files, and nest key are
  0600.
- Run as an unprivileged user (the image does).
- Uploads: validate content type and size, never trust the filename for a path,
  and store under server-generated names.
- Attachment files are deleted through the retry queue, never inline in a
  request path.
- Never log or commit private keys, tokens, database dumps, or production data.

## Input handling and abuse

- Validate field lengths, types, and ranges before writes.
- Bound request bodies and WebSocket frames; rate-limit auth, message sends,
  uploads, invites, and gateway connections.
- Return the protocol error envelope with a request ID; never leak stack traces
  or SQL errors to clients.
- Ignore unknown optional request fields where safe. API v1 is additive-only.

## Gateway

- Authenticate IDENTIFY with an access token.
- Validate every payload against the protocol; reject unknown opcodes.
- Bound the resume buffer and session count.
- Heartbeats and resume rules follow `huginn-protocol` (N04).

## Retention and storage reclamation

- Retention is owner-controlled and off by default.
- Eviction is asynchronous and never blocks message inserts.
- Attachment deletion is queued and retried with backoff.
- `VACUUM` is an explicit admin action, never part of a request path.

## Outbound requests

Any nest-side fetch (flock registration, health, future embeds) uses one
SSRF-safe client: HTTPS only, resolve and reject loopback/private/link-local/
metadata addresses, re-check at dial time, cap redirects, response size, and
time. Never proxy arbitrary user URLs.

## Lua sandbox (N12)

- Scripts get capabilities, not ambient authority.
- The runtime omits `os`, `io`, `package`, and `debug`.
- Enforce instruction, memory, wall-clock, and storage quotas.
- Admin review is required before a script is enabled.

## Logging

- Request logs include request ID, method, route, status, and duration. They do
  not include tokens, signatures, request bodies, query strings, message
  contents, private keys, or IP addresses until a log retention policy exists.
- Errors are logged with the request ID; client responses stay generic.

## Transport and deployment

- Terminate TLS at a reverse proxy; the public surface is HTTPS only.
- Keep the nest on a loopback or private interface behind the proxy.
- Never expose the data directory or SQLite over the network.
- Back up before destructive migrations; encrypt and expire backups.
- Keep dependencies pinned and review advisories; run `make check` in CI.

## Reporting a vulnerability

Do not open a public issue for an exploitable finding. Contact the maintainers
privately with reproduction steps, affected version/commit, and impact. Do not
include real user data, production tokens, private keys, or database dumps.
