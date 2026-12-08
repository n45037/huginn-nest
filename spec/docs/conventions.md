# Protocol conventions

Status: draft, applies to v1. Normative for every Huginn REST endpoint, gateway
message, schema, and fixture. Schemas define the bytes; this document defines
the behavior that schemas cannot express.

The key words MUST, MUST NOT, REQUIRED, SHOULD, SHOULD NOT, MAY, and OPTIONAL
are used as described in RFC 2119.

All identifiers, keys, tokens, signatures, and hostnames in examples are
test-only values. Never use them outside fixtures and documentation.

## 1. Transport and encoding

- REST endpoints are served over HTTPS. Plain HTTP is permitted only for
  loopback development addresses.
- The gateway uses WSS. Plain WS is permitted only for loopback development.
- JSON bodies are UTF-8 encoded and use `application/json`. A `charset`
  parameter is ignored. Servers reject unsupported media types with `415`.
- REST JSON request bodies are limited to 1 MiB. Larger uploads use the media
  upload flow defined in `docs/media.md` once that document exists.
- Field names are `snake_case`. Clients MUST NOT depend on object key order.
- Servers MUST NOT return `null` for a field that the schema marks as a
  non-nullable string, number, boolean, object, or array. Absent optional
  fields and `null` are distinct; schemas say which is allowed.
- Authentication responses MUST send `Cache-Control: no-store`.

## 2. Identifiers

Entity IDs are ULIDs with a type prefix:

```text
<prefix>_<ulid>
```

The ULID is 26 uppercase Crockford base32 characters, excluding `I`, `L`, `O`,
and `U`. The complete ID matches:

```text
^(usr|msg|chn|rm|nst|inv|att|role|rpt)_[0-9A-HJKMNP-TV-Z]{26}$
```

| Prefix | Entity | Example (test-only) |
|---|---|---|
| `usr` | User | `usr_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `msg` | Message | `msg_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `chn` | Channel | `chn_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `rm` | Room | `rm_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `nst` | Nest | `nst_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `inv` | Invite | `inv_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `att` | Attachment | `att_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `role` | Role | `role_01ARZ3NDEKTSV4RRFFQ69G5FAV` |
| `rpt` | Report (flock) | `rpt_01ARZ3NDEKTSV4RRFFQ69G5FAV` |

Rules:

- IDs are opaque. Clients MUST NOT decode the ULID timestamp, construct an ID,
  sort by ID, or infer an entity type from anything except the prefix.
- The prefix MUST match the entity type. A `chn_` prefix on a user ID is
  invalid.
- Servers MUST reject an ID with a malformed prefix or ULID where an ID is
  required, using `400 invalid_request`.
- New entity types get a new prefix in a minor spec release. Clients MUST NOT
  reject a response solely because it contains an unknown prefix in a field
  typed as a generic ID.
- Tokens, cursors, request IDs, resume tokens, and opaque credentials are not
  entity IDs and do not carry a type prefix.

## 3. Timestamps and durations

- Timestamps are RFC 3339 strings in UTC with exactly millisecond precision:
  `2026-12-08T12:00:00.000Z`. The pattern is
  `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`.
- Servers MUST emit this form. Requests SHOULD use it; servers MAY accept other
  valid RFC 3339 offsets, but MUST normalize before storage.
- Clients SHOULD parse the general RFC 3339 grammar rather than the exact
  pattern, so a future relaxation does not break them.
- Durations use integer fields with an explicit unit suffix, such as
  `expires_in_ms` or `heartbeat_interval_ms`. Bare numeric durations are not
  allowed.
- Time comparisons use the absolute instant, not string ordering, because
  offsets may differ.

## 4. Cursor pagination

List endpoints are cursor-based. Cursors are opaque strings produced by the
server; clients MUST NOT parse or construct them.

- `limit` is an optional integer from 1 to 100. The endpoint default is 50
  unless it documents otherwise.
- Generic list endpoints accept an opaque `cursor`.
- Message list endpoints accept `before`, `after`, or `around` with an opaque
  cursor. At most one selector is allowed per request.
- A list response has this envelope:

```json
{
  "items": [],
  "page": {
    "next": null,
    "prev": null,
    "has_more": false
  }
}
```

`page.next` and `page.prev` are opaque cursors or `null`. `page.has_more` is
true when another page exists in at least one direction. The meaning of
"next" and "prev" is defined per endpoint; for time-ordered collections,
`prev` walks toward older items and `next` toward newer items.

- A cursor is valid only for the endpoint and filter set that produced it. It
  MAY expire; an expired or mismatched cursor returns
  `400 invalid_cursor`.
- Servers MUST return a stable order for a given cursor sequence and MUST NOT
  skip or duplicate items within one walk, short of concurrent deletion.
- `items` MUST be present even when empty. An empty page with `has_more` true
  is allowed when the selected window contains no visible items.

## 5. Error envelope

Every non-2xx JSON response uses one envelope:

```json
{
  "error": {
    "code": "invalid_request",
    "message": "The request body is invalid.",
    "details": null,
    "request_id": "test-request-id-0001"
  }
}
```

- `code` is a stable, lowercase `snake_case` machine token matching
  `^[a-z][a-z0-9_]*$`.
- `message` is human-readable English for logs and diagnostics. Clients MUST
  NOT parse or display it as a stable API.
- `details` is an object or `null`. Its shape is defined per code. Unknown
  detail keys MUST be ignored.
- `request_id` is the same opaque value returned in the `X-Request-Id`
  response header.

The canonical code catalog, HTTP status mapping, and `details` shapes are in
[`errors.md`](errors.md). This section defines the envelope, the request-ID
rule, and the fields every implementation must carry. v1 adds codes; it never
removes or renames one, and clients MUST handle unknown codes through their HTTP
status.

## 6. Request IDs

- Every response, including errors, carries `X-Request-Id`, an opaque string of
  1 to 128 URL-safe characters.
- A client MAY send `X-Request-Id` to correlate a request. A server MAY honor
  it only if it is 1 to 128 URL-safe characters; otherwise the server
  generates a new one.
- Request IDs are for diagnostics only. They MUST NOT be used for
  authentication, authorization, idempotency, or routing decisions.
- An error envelope repeats the request ID in `error.request_id`.

## 7. Authentication

### 7.1 Bearer access tokens

Protected REST endpoints require:

```http
Authorization: Bearer <access_token>
```

- Access tokens are opaque to clients. A server MAY use a JWT internally, but
  clients MUST NOT inspect or validate token contents.
- Tokens MUST be sent only in the `Authorization` header over HTTPS. Tokens
  MUST NOT appear in URLs, query strings, logs, or crash reports.
- An absent or malformed header returns `401 unauthorized`; an expired token
  returns `401 token_expired`; a revoked token returns `401 token_revoked`.

### 7.2 Ed25519 challenge-response

A user authenticates by proving possession of an Ed25519 private key.

Encoding:

- Public keys are the raw 32-byte Ed25519 public key, base64url without
  padding (43 characters).
- Signatures are the raw 64-byte Ed25519 signature, base64url without padding
  (86 characters).
- Challenges are 32 random bytes, base64url without padding (43 characters),
  generated by the server with a cryptographically secure random source.
- `base64url` means RFC 4648 section 5 with `-` and `_` and no `=` padding.

Flow:

1. The client sends its public key to `POST /api/v1/auth/challenge`.
2. The server returns a challenge, its `nest_id`, and `expires_at`.
3. The client signs the canonical byte string below with its Ed25519 private
   key.
4. The client sends the public key, challenge, and signature to
   `POST /api/v1/auth/verify`.
5. For an existing account, the server verifies the signature, consumes the
   challenge, and returns a token pair. A new public key registers once with
   `POST /api/v1/auth/register`, using the same challenge and signature rules.

Canonical signing bytes are the UTF-8 encoding of:

```text
HUGINN-AUTH-V1\n
<nest_id>\n
<challenge>
```

The literal `\n` is one LF byte (`0x0A`). There is no trailing newline. The
`nest_id` is the value from the challenge response and MUST match the serving
nest. The challenge is the ASCII base64url string, not its decoded bytes.

Rules:

- A challenge is valid for 60 seconds, is single-use, and is bound to the
  requested public key and nest. A server MUST reject it after use, expiry, or
  if presented with a different key or nest.
- The server MUST verify the signature before issuing tokens.
- Failed verification returns `401 invalid_signature`; an expired, reused, or
  unknown challenge returns `401 challenge_expired`.
- Challenge issuance is rate-limited per source and per public key.
- User IDs are derived server-side from the public key. Clients MUST NOT
  assume an ID is a hash of the key.

### 7.3 Token lifetime and rotation

- Access tokens SHOULD live 15 minutes. Refresh tokens SHOULD live 30 days.
  Exact lifetimes are exposed in the token response as `access_expires_at` and
  `refresh_expires_at`.
- Refresh tokens rotate on every successful refresh. The old refresh token is
  invalid immediately.
- Reuse of an already-rotated refresh token MUST revoke the entire token family
  and return `401 token_revoked`.
- Logout revokes the presented refresh token. Clients MUST discard both tokens
  locally after logout regardless of the response.
- A server MAY revoke all sessions for a user; the next authenticated request
  then fails with `401 token_revoked`.

### 7.4 Registration

Registration creates the account; verification authenticates an existing one.

1. The client requests a challenge for its public key exactly as in 7.2.
2. The client signs the canonical byte string and calls
   `POST /api/v1/auth/register` with the public key, challenge, signature,
   username, optional display name, and an invite code when required.
3. The server verifies the signature and creates the account atomically.
4. The response is `201` with the same token pair shape used by verify.

Rules:

- A public key has at most one account per nest. Registering an existing key
  returns `409 already_registered`; the client then authenticates with
  `POST /api/v1/auth/verify`.
- If the nest allows open registration, `invite_code` MAY be omitted. If it
  does not, a missing or unusable invite returns `403 registration_closed`;
  an unknown, expired, exhausted, or revoked code returns `403 invalid_invite`.
- An invite is consumed exactly once, atomically with account creation. A
  failed registration MUST NOT consume it.
- Usernames are case-insensitive, stored lowercase, and unique per nest. A
  collision returns `409 username_taken`. The display name defaults to the
  username.
- Registration enforces the same challenge expiry, single-use, key binding, and
  nest binding as verification.
- Banned public keys cannot register or verify; both return `403 forbidden`.
- Registration is rate-limited per source and per public key.
- The returned access and refresh tokens follow 7.3.

### 7.5 Identity key rotation

A nest identity key is the Ed25519 key advertised as `public_key` in the nest
well-known document. Rotation is an operator action with a strict order:

1. Generate the new key pair and persist it safely.
2. Publish the new `public_key` in `/.well-known/huginn` while the old key still
   accepts the current listing.
3. Submit the signed flock update with the new key. The flock fetches the
   well-known document, requires `public_key` to match the signed key and
   `nest.public_url` to match the signed URL, and replaces the listing.
4. After a successful update, the old key MUST NOT authorize a registration,
   update, delete, or listing. A request signed with the old key returns
   `401 invalid_signature`.

A flock MUST NOT accept a key that is not present in the fetched well-known
document. A nest MUST NOT publish a new key and continue signing with the old
one. User key rotation is not part of v1; a user who loses a key creates a new
identity and is treated as a new account.

## 8. Idempotency

- Message creation carries a client-generated `nonce`: 16 to 128 printable
  ASCII characters, unique per author.
- Servers deduplicate by `(author_id, nonce)` for at least 24 hours. A retry
  with the same nonce and equivalent content returns the original message with
  the original ID.
- Reusing a nonce with different content returns `409 nonce_conflict`.
- Nonces are not secrets and MUST NOT be used for authentication.
- Other mutating endpoints use their natural idempotency rules documented per
  endpoint; v1 does not define a general `Idempotency-Key` header.

## 9. Unknown fields and forward compatibility

v1 evolves additively.

- Clients MUST ignore unknown JSON object members, unknown response headers,
  unknown error codes, and unknown gateway event types. They MUST NOT fail a
  request or close a healthy connection solely because of them.
- Servers MUST ignore unknown JSON object members in request bodies when they
  are not needed to interpret the request, and MUST NOT reject a request solely
  because it contains one.
- Servers MUST NOT echo unknown client fields into responses.
- Gateway clients MUST ignore `DISPATCH` events whose `d.event` value is not
  known to them.
- Adding a required request field is a breaking change and requires v2.
  Adding a new optional request field is additive.
- Enum values are open unless a schema explicitly lists them. Clients MUST
  preserve and ignore unknown values.

## 10. Version negotiation

- REST endpoints live under `/api/v1`. The path version is part of the
  contract, not an implementation detail.
- `GET /.well-known/huginn` advertises `spec_version`, supported REST API
  versions, supported gateway versions, and feature flags. It is public and
  unauthenticated.
- `GET /.well-known/huginn-flock.json` advertises the flock spec version,
  supported flock REST versions, and features. Flock clients apply the same
  highest-common-version rule and MAY configure multiple independent flocks.
- Feature flags are booleans. `media` gates the media subsystem, `voice` gates
  voice sessions and `VOICE_SIGNAL`, and `video` gates video and screen tracks.
  An absent `voice` or `video` flag inherits `media`; an explicit false value
  disables the surface. See [`media.md`](media.md).
- A client chooses the highest REST and gateway versions it supports that the
  nest advertises.
- The gateway negotiates in `HELLO` and `IDENTIFY`: the server advertises a
  version in `HELLO`, the client selects one in `IDENTIFY`. An unsupported or
  missing selection closes the connection with code `4001`.
- Servers SHOULD send `Huginn-Spec-Version: <SPEC_VERSION>` on REST responses.
  Clients MAY log it and MUST ignore values they do not recognize.
- A gateway announcement of a version the client does not support is not a
  protocol error; the client disconnects cleanly with close code `1000` and
  reports an upgrade requirement.

## 11. Rate limits

- Rate-limited responses use `429 rate_limited`.
- Servers SHOULD send these headers on all REST responses:
  `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset`
  (Unix epoch seconds, UTC).
- A `429` response MUST include `Retry-After` in seconds and SHOULD include
  `error.details.retry_after` with the same integer.
- Clients MUST honor `Retry-After` before retrying and SHOULD use exponential
  backoff with jitter for repeated failures.
- The gateway's heartbeat rules are the liveness rate limit; application
  messages are additionally subject to per-user gateway limits documented in
  `docs/gateway.md`.

## 12. Security requirements

- TLS is mandatory outside loopback development.
- Servers MUST validate signatures before any state change tied to identity.
- Servers MUST compare secrets in constant time where practical.
- Servers MUST NOT reflect access tokens, refresh tokens, private keys,
  signatures, or challenge values in logs or error messages.
- Servers MUST apply size, count, and rate limits before expensive work.
- Fixtures and examples MUST NOT contain real credentials or private data.
- SSRF and upload constraints for media are defined in `docs/media.md` once
  that document exists and are mandatory for implementations.
- Flock verification of nest well-known documents MUST enforce the SSRF,
  redirect, size, timeout, and matching rules in [`flock.md`](flock.md).

## 13. Change control

- This document is normative. If it and a schema disagree, the schema defines
  the bytes and this document defines the required behavior; the disagreement
  is a bug and MUST be fixed in this repository first.
- Any change to a released v1 rule follows `docs/compatibility.md`.
- New conventions require a changelog entry and a schema or fixture update when
  they affect the wire format.
