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

- Ed25519 challenge-response over the protocol's canonical UTF-8 bytes.
- Challenges are 32 random bytes, single-use, expiring after 60 seconds, and
  bound to the public key and nest. They are public values, not secrets, and are
  never logged.
- Access tokens are short-lived EdDSA JWTs signed by a dedicated key at
  `data/auth_ed25519.key`; refresh tokens are opaque, hashed with SHA-256 at
  rest, rotated on use, and revoked on logout.
- Refresh reuse revokes the entire token family. Access tokens carry the family
  ID and are rejected once the family is revoked.
- Rate-limit challenge, verify, register, refresh, and logout.
- Banned accounts cannot register, verify, refresh, or authenticate.
- The nest identity key signs the nest's own identity and flock listings; user
  keys are never accepted as the nest key. The identity key and the auth signing
  key are separate files with mode 0600.
- Auth audit rows record event, outcome, user ID, request ID, and a detail token;
  they never contain credentials, signatures, challenges, invite codes, or
  source addresses.
- Invite codes are 24 random bytes encoded as base64url. Only the SHA-256 hash is
  stored; the raw code is printed once by `nest invite create` and is never
  logged or written to an audit row. Invite redemption is rate-limited by the
  registration limits.
- See `docs/auth.md` for the complete flow, configuration, and recovery notes,
  and `docs/members.md` for the invite and member model.

## Authorization

- Resolve permissions in exactly one package and enforce them at the HTTP
  handler and gateway dispatch boundary.
- Never trust client-side permission checks or hidden UI.
- Every protected route and every gateway dispatch checks authentication and
  permissions before touching the store.
- Effective permissions start with the default `@everyone` role, OR every
  assigned role, apply `ADMINISTRATOR`, then channel overwrites. The owner
  bypasses everything. A permission that was never granted is denied.
- Role CRUD requires `MANAGE_ROLES` and the position hierarchy. Non-owner,
  non-administrator actors cannot create, edit, delete, or assign a role at or
  above their highest role position.
- A member may rename only themselves. Renaming another member requires
  `MANAGE_ROLES`.
- Hidden channels look absent (`404`) and are omitted from list responses. Their
  messages and events are not delivered.
- Retention settings are owner-only. Any other authenticated member receives
  `403 forbidden` on `GET` or `PATCH /api/v1/nest/retention`; this is an
  `is_owner` check, not a permission bit.
- Role create/update/delete and CLI role assignment write `audit_log` rows.
  There is no audit API in the pinned contract.
- Moderation endpoints (kick/ban/timeout) and `member.remove` are not
  implemented because the pinned contract does not define them. `banned_until`
  remains enforced by authentication for out-of-band bans.

## Voice and media (N10/N11)

- `VOICE_SIGNAL` is accepted only after `IDENTIFY` and only when the connection
  advertised `media.v1`. A missing capability or a malformed frame closes
  `4000`; sustained signaling abuse closes `4009`.
- The gateway validates frame shape, SDP size (256 KiB), and candidate size
  (2048 bytes) before the media service touches Pion. The media service applies
  a per-session signal budget; the gateway applies an outer frame budget.
- A session ID is not a credential. Signals are authorized against the
  authenticated user, the refresh-token family, and the active session; a
  member cannot signal for another member and a foreign or expired ID produces
  a fatal `unknown_session`/`session_expired` error.
- SDP, ICE candidates, TURN credentials, and source addresses are never logged
  or included in dispatches. `voice.state` and `voice.speaking` contain only
  roster fields. Lifecycle logs use user, channel, and session IDs.
- TURN credentials are ephemeral and per-session
  (`username = <expiry>:<user_id>`, `credential = base64(HMAC-SHA1(secret,
  username))`). The TURN secret must be at least 16 characters and must match
  coturn's `static-auth-secret`; it is never written to the database.
- Media is DTLS-SRTP between each client and the SFU. Plain RTP, a missing
  fingerprint, or a changed certificate is rejected by the client's stack. The
  operator's nest can see media by design; this is not end-to-end encryption.
- Joins require `VIEW_CHANNEL` and `CONNECT`; `SPEAK` gates publishing audio and
  `STREAM` gates video, screen share, and the `self_video`/`self_stream` flags.
  Server mute/deafen require `MUTE_MEMBERS`/`DEAFEN_MEMBERS` plus the role
  hierarchy.
- Video is forwarded only for a publisher whose live `STREAM` bit is set. The
  check runs at packet time, so losing `STREAM` stops video without waiting for
  a renegotiation. A video m-line from a member without `STREAM` is drained and
  never attached to subscribers, so the failure does not break their audio.
- Layer selection and REMB handling are server-side. Keyframe requests are
  rate-limited per source so a subscriber cannot amplify PLI traffic. Incoming
  video header extensions are dropped rather than trusted; the sender path adds
  the extension negotiated with that subscriber.
- Sessions are in memory and bound to the refresh-token family. The wire
  contract cannot name a single gateway connection, so any connection in the
  family closing ends the session; this limitation is documented rather than
  hidden.
- Voice and video endpoints and `VOICE_SIGNAL` are gated by the
  `media`/`voice`/`video` feature flags. Disabled nests return
  `503 voice_unavailable` on join and close signaling with `4000`.
- Expose only the HTTP port and the configured UDP media range. Do not proxy
  media through the reverse proxy. See `docs/voice.md` and `docs/video.md` for
  firewall, Docker, codec, bandwidth, and coturn examples.

## Database and files

- Use parameterized SQL only; never concatenate user input.
- The data directory is 0700. The database, WAL/SHM files, and nest key are
  0600.
- Run as an unprivileged user (the image does).
- Uploads: validate content type and size, never trust the filename for a path,
  and store under server-generated names.
- Attachment files live under `data/attachments` with 0600 files and 0700
  directory. Storage keys are random and never exposed.
- Filenames are reduced to one path component; control characters and `.`/`..`
  are rejected. The declared media type is allowlisted, images are decoded for
  dimensions, and downloads are forced to `application/octet-stream` with
  `Content-Disposition: attachment` and `nosniff`.
- Attachment files are deleted through the retry queue, never inline in a
  request path. Unattached uploads are pruned after 24 hours.
- Never log or commit private keys, tokens, database dumps, or production data.

## Input handling and abuse

- Validate field lengths, types, and ranges before writes.
- Bound request bodies and WebSocket frames; rate-limit auth, message sends
  (120/min per member plus channel slowmode), uploads (30/min per member),
  invites, and gateway connections.
- Attachment uploads are capped at 25 MiB per file; JSON bodies are capped at
  1 MiB even though the transport allows the attachment maximum for multipart
  requests.
- Return the protocol error envelope with a request ID; never leak stack traces
  or SQL errors to clients.
- Ignore unknown optional request fields where safe. API v1 is additive-only.

## Gateway

- Authenticate only in `IDENTIFY`; never accept tokens from the URL, query,
  cookies, or handshake headers.
- Validate the gateway version and token before `READY`; reject with `4001`,
  `4002`, or `4003` as appropriate.
- Bound frame size, send-queue depth, write deadlines, and heartbeat rate.
- Re-check the session on heartbeats; revoke live sessions with `4010` and ban
  with `4003`.
- Resume tokens are random, single-use, hashed in memory, and expire. They are
  bearer credentials for replaying private events and are never logged.
- Authorize every dispatch at enqueue and replay time. N04 presence, N06 member
  events, and N07 role events are nest-scoped. N05 message events are
  channel-scoped: the gateway checks `VIEW_CHANNEL` before live delivery and
  re-checks the resuming member's viewable set before replay.
- Member events contain public profile fields only; never public keys, tokens, or
  moderation internals.
- Role events contain role metadata only; no member secrets.
- Close slow clients instead of queueing unbounded output.
- Shutdown closes sessions with `4011` before SQLite closes.
- See `docs/gateway.md`.

## Retention and storage reclamation

- Retention is owner-controlled and off by default.
- Eviction is asynchronous and never blocks message inserts. The insert path
  only sends a coalesced, non-blocking wake signal.
- Settings updates validate the merged configuration and persist all fields in
  one transaction, so an invalid `PATCH` cannot partially apply.
- Eviction runs in batches inside a transaction; the worker stops when the
  setting is disabled or the stored count reaches the cap.
- Attachment deletion is queued and retried with backoff. Eviction never unlinks
  a file inline.
- Disk reclamation (`incremental_vacuum` plus a WAL checkpoint) runs only in the
  retention worker, never in a request path.
- `VACUUM` is an explicit admin action, never part of a request path.
- The worker logs counts and lag but never message contents or storage keys.

## Outbound requests

Any nest-side fetch (flock registration, health, future embeds) uses one
SSRF-safe client: HTTPS only, resolve and reject loopback/private/link-local/
metadata addresses, re-check at dial time, cap redirects, response size, and
time. Never proxy arbitrary user URLs.

## Lua sandbox (N12)

- Scripts get capabilities, not ambient authority. The manifest is validated at
  install time, checked in the child, and re-checked in the parent for every
  host call.
- Each invocation runs in a short-lived child process with an empty environment.
  The child opens only the base, table, string, and math libraries and removes
  `dofile`, `loadfile`, `load`, `loadstring`, `getfenv`, `setfenv`,
  `collectgarbage`, `module`, `require`, and `newproxy`. It never opens `os`,
  `io`, `package`, `debug`, `coroutine`, or `channel`; there is no filesystem,
  network, database, or key access.
- Wall-clock, memory, host-call, log, storage, source, script-count, fan-out,
  and queue limits are enforced as described in `docs/lua.md`. The memory
  watchdog exits only the disposable child.
- Script messages are authored by the script owner and require the owner's live
  `VIEW_CHANNEL` and `SEND_MESSAGES` permissions. Bans apply immediately. Sends
  are capped at 60 per script per minute and publish ordinary `message.create`
  events.
- Message and voice hooks only run when the owner can currently view the
  channel; member hooks are nest-wide.
- Scripts are installed and enabled only by a local operator with access to the
  data directory. The pinned protocol has no remote admin surface.
- `on_member_leave` is wired but has no producer until the nest has a
  member-leave flow.
- gopher-lua v1.1.2 has no instruction hook or UTF-8 library; wall-clock and
  memory limits are the CPU/memory boundary, and `utf8` is unavailable.

## Admin, metrics, and backups (N13)

- The metrics/pprof listener is disabled by default and separate from the public
  API. It binds to loopback by default; a non-loopback bind requires a token of
  at least 16 characters. Tokens are compared in constant time and never logged.
- pprof is a separate opt-in because profiles can pause the process. Keep the
  admin listener on a private interface or behind a private proxy.
- Public responses carry `X-Content-Type-Options: nosniff`,
  `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, a deny-all CSP,
  `Cross-Origin-Resource-Policy: same-origin`, and a restrictive
  `Permissions-Policy`. HSTS is sent only when `public_url` is HTTPS.
- JSON request bodies are capped at 1 MiB before binding; attachments keep the
  larger multipart limit and their own content/size validation. No nest code
  performs outbound HTTP fetches, so there is no SSRF surface in v1; the flock
  client is a future addition and must use the SSRF-safe client.
- Backups contain the database, both private keys, and every attachment. They
  are written 0600 and must be stored as secrets. Restore verifies every
  manifest hash and rejects absolute paths, `..`, symlinks, duplicate entries,
  and non-regular files before extraction.
- `nest db integrity` runs SQLite `integrity_check` and `foreign_key_check`;
  operators should run it before and after upgrades.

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
