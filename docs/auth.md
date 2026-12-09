# Identity and auth — Huginn Nest

Status: N02 identity plus N06 invite redemption, pinned to `huginn-protocol` `1.0.0-rc.2`.
Normative sources: `spec/docs/conventions.md` section 7,
`spec/docs/errors.md`, and the auth operations in `spec/openapi/nest.v1.yaml`.
This document describes the nest implementation, not new wire behavior.

## Endpoints

| Method | Path | Auth | Result |
|---|---|---|---|
| POST | `/api/v1/auth/challenge` | none | `200` challenge, nest ID, expiry |
| POST | `/api/v1/auth/register` | challenge signature | `201` token pair |
| POST | `/api/v1/auth/verify` | challenge signature | `200` token pair |
| POST | `/api/v1/auth/refresh` | refresh token | `200` rotated token pair |
| POST | `/api/v1/auth/logout` | refresh token | `204` always for a well-formed token |
| GET/PATCH | `/api/v1/users/@me` | bearer access token | `200` user profile |
| GET | `/api/v1/users/{user_id}` | bearer access token | `200` member profile |

Every auth response sends `Cache-Control: no-store`. Every JSON body must be
`application/json` (a charset parameter is accepted); anything else returns
`415 unsupported_media_type`. All errors use the shared
`{"error":{code,message,details,request_id}}` envelope.

## Encoding

- Public keys: raw 32-byte Ed25519 key, base64url without padding (43 chars).
- Signatures: raw 64-byte Ed25519 signature, base64url without padding (86 chars).
- Challenges: 32 secure random bytes, base64url without padding (43 chars).
- Refresh tokens: 32 secure random bytes, base64url without padding (43 chars).
- Timestamps: RFC 3339 UTC with exactly millisecond precision.

`base64url` means RFC 4648 section 5 with `-` and `_` and no `=`. The nest
rejects non-canonical encodings.

## Challenge-response

1. The client calls `POST /auth/challenge` with `public_key`.
2. The nest stores a single-use challenge bound to the key and nest ID for 60
   seconds and returns `nest_id`, `challenge`, and `expires_at`.
3. The client signs the UTF-8 bytes:

   ```text
   HUGINN-AUTH-V1\n
   <nest_id>\n
   <challenge>
   ```

   The literal `\n` is one LF byte. There is no trailing newline. The challenge
   is the ASCII base64url string, not decoded bytes.
4. The client calls `/auth/verify` (existing account) or `/auth/register` (new
   account) with the public key, challenge, and signature.

A challenge is consumed atomically. It is rejected after use, after 60 seconds,
for a different public key, or for a different nest. Failed verification returns
`401 invalid_signature`; unknown, expired, replayed, or mismatched challenges
return `401 challenge_expired`.

Challenge values are public, not secrets, but they are still never written to
logs or audit rows.

## Registration

Registration is one account per public key per nest.

- Usernames are lowercased, unique per nest, 2–32 characters, and limited to
  `a-z`, `0-9`, `.`, `_`, and `-`, with a letter or digit at both ends.
- `display_name` defaults to the username and is 1–64 characters.
- The account ID is a server-generated `usr_` ULID. Clients must not derive it
  from the key.
- `409 already_registered` means the key already has an account; use
  `/auth/verify` instead.
- `409 username_taken` means another key owns the handle.
- `403 registration_closed` includes `details.invite_required = true`.
- `403 invalid_invite` means the code is unknown, expired, exhausted, or
  revoked.
- An invite is consumed exactly once, atomically with account creation. A failed
  registration rolls back the challenge and the invite and never creates a
  partial account.
- Invite codes are 32-character base64url tokens. Only their SHA-256 hash is
  stored; codes are never logged or written to audit rows.

Configuration supports three registration modes:

```toml
[auth]
registration = "open"     # anybody with a key may register; invite ignored
# registration = "invite" # a valid active invite is required
# registration = "closed" # no new accounts, even with an invite
```

`HUGINN_AUTH_REGISTRATION` overrides the TOML value. In `invite` mode a missing
or blank code returns `registration_closed` with `invite_required = true`; an
unusable code returns `invalid_invite`. A fresh invite-only nest has no implicit
first-user exemption, so the operator creates the first invite with
`nest invite create`. See `docs/members.md` for the operator commands and the
invite model.

Banned accounts cannot register, verify, refresh, or use an access token. They
receive `403 forbidden`.

The first account created in a nest becomes its owner. The owner flag is stored
on `users.is_owner` with a single-owner unique index; an upgrade promotes the
earliest existing account. N03 uses the flag for room/channel management. There
is no ownership transfer API yet.

## Tokens

Access tokens are EdDSA JWTs signed by a dedicated key. The wire contract treats
them as opaque, so clients must not inspect or validate them. Claims are an
internal detail:

| Claim | Meaning |
|---|---|
| `iss` | nest ID |
| `sub` | user ID |
| `fam` | refresh-token family ID |
| `iat` | issued-at Unix seconds |
| `exp` | expiry Unix seconds |

Refresh tokens are random opaque strings. Only the SHA-256 hash is stored. Each
login creates a token family; every successful refresh rotates the token inside
that family.

- Access tokens default to 15 minutes.
- Refresh tokens default to 30 days.
- The response exposes both expiries as protocol timestamps.
- Refresh reuse revokes the entire family and returns `401 token_revoked`.
- Logout revokes the presented refresh token and is idempotent for any
  well-formed token, including unknown and already-revoked values.
- Revoking a family invalidates its access tokens on their next request.

REST authentication accepts exactly `Authorization: Bearer <token>`. Missing or
malformed headers return `401 unauthorized`; expired tokens return
`401 token_expired`; revoked families return `401 token_revoked`.

## Keys

| File | Purpose | Mode |
|---|---|---|
| `data/nest_ed25519.key` | Nest identity and flock signing | 0600 |
| `data/auth_ed25519.key` | Access-token JWT signing | 0600 |

Both are PKCS#8 DER files created on first start inside the 0700 data directory.
They are distinct keys. Never log, commit, or expose either one.

- Deleting `auth_ed25519.key` rotates the access-token key; every existing
  session becomes invalid and the next start creates a new key. Refresh tokens
  remain in the database but can no longer produce the same access tokens.
- The nest identity key follows the protocol rotation order documented in
  `spec/docs/conventions.md` section 7.5.
- User key rotation is not part of v1. A user who loses their private key loses
  access to that account; they must register a new key under a new username.

Back up both keys with the database. A restore without them changes session
validity or the nest identity.

## Configuration

```toml
public_url = "https://nest.example.com"

[auth]
registration = "open"          # open | closed
access_token_ttl = "15m"
refresh_token_ttl = "720h"     # 30 days
challenge_ttl = "60s"          # 1s..10m
rate_limit_per_minute = 30     # 0 disables
registration_limit_per_hour = 20
```

Environment equivalents:

```text
HUGINN_PUBLIC_URL
HUGINN_AUTH_REGISTRATION
HUGINN_AUTH_ACCESS_TOKEN_TTL
HUGINN_AUTH_REFRESH_TOKEN_TTL
HUGINN_AUTH_CHALLENGE_TTL
HUGINN_AUTH_RATE_LIMIT_PER_MINUTE
HUGINN_AUTH_REGISTRATION_LIMIT_PER_HOUR
```

`public_url` must be an absolute `http` or `https` URL with no credentials,
query, or fragment. It is advertised as `nest.public_url` in the well-known
document.

## Rate limits

Challenge, verify, refresh, and logout use a fixed-window limiter keyed by the
direct source address; challenge, verify, and register are also keyed by public
key. Registration has its own hourly limit. Limits are in memory and reset on
restart.

A limited request returns `429 rate_limited` with `Retry-After`,
`details.retry_after`, and `Cache-Control: no-store`.

The source address is the direct peer address. Behind a reverse proxy that does
not preserve the client address, all clients share the proxy's bucket. That is a
safe failure mode (stricter limits), but operators should size the limits
accordingly. Do not trust arbitrary `X-Forwarded-For` headers.

## Audit

`auth_audit` records event, outcome, optional user ID, request ID, an internal
detail token, and a timestamp. Events include challenge, register, verify,
refresh (including reuse), logout, revoked-family and banned authorization
failures, and rate-limit rejections. Missing, malformed, or expired bearer
tokens are rejected without a database write so unauthenticated spam cannot
grow the audit table.

Audit rows never contain access tokens, refresh tokens, private keys,
signatures, challenge values, invite codes, message contents, or IP addresses.
The table is internal in N02; no admin API or retention policy exists yet.

## Recovery

- **Lost user private key:** unrecoverable by design in v1. Register a new key
  and username.
- **Compromised refresh token:** refresh reuse detection revokes the family.
  Otherwise an operator can delete the family row or the user can log out from
  the compromised session.
- **Compromised access token:** it expires within `access_token_ttl`. Revoke the
  family by revoking a refresh token in it (for example through logout) or by
  deleting the family row until a session-management API lands.
- **Lost auth signing key:** restore it from backup, or accept that all sessions
  are invalidated after a new key is created.
- **Lost nest identity key:** restore it from backup; otherwise the nest is a new
  identity to flock and clients.

## Profiles

Authenticated members can read any member profile with
`GET /api/v1/users/{user_id}`. `PATCH /api/v1/users/@me` updates only the
caller:

- `display_name` is trimmed and must be 1–64 Unicode code points.
- `avatar_url` is an HTTPS URL up to 2048 characters; explicit `null` clears it.
- Omitting a field leaves it unchanged; an empty object is `400 invalid_request`.
- A committed profile change emits `member.update` to every connected member.

Public keys are never exposed in profile responses.

## Not implemented yet

- Invite management over HTTP. The pinned `1.0.0-rc.2` contract has no invite
  CRUD endpoints; N06 manages invites with `nest invite` commands. Redemption
  through `POST /auth/register` is implemented.
- Role assignment over HTTP. The pinned contract makes `Member.roles` read-only;
  N07 exposes `nest member role add/remove` as an operator command.
- Kick, ban, and timeout endpoints; `banned_until` is enforced for out-of-band
  bans, and `timeout_until` has no defined enforcement yet.
- Session-management APIs.
- Per-route distributed rate limiting; the limiter is process-local.

Gateway authentication is implemented in N04; see `docs/gateway.md`. Gateway
sessions validate the access token once in `IDENTIFY` and re-check revocation and
bans on heartbeats; access-token expiry alone does not close a live session.
