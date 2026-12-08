# Errors

Status: normative. This document is the single catalog for REST errors, gateway
close codes, and `VOICE_SIGNAL` error codes. The JSON Schemas define the bytes;
this document defines the code semantics.

## 1. The REST error envelope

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

- `code` is a stable lowercase `snake_case` token matching
  `^[a-z][a-z0-9_]*$`.
- `message` is human-readable English for logs and diagnostics. Clients MUST
  NOT parse it or display it as a stable API.
- `details` is an object or `null`. Its shape is defined per code. Unknown
  detail keys MUST be ignored.
- `request_id` is the same opaque value returned in the `X-Request-Id`
  response header. It is for diagnostics only and MUST NOT be used for
  authentication, authorization, idempotency, or routing.
- Every response, including errors, carries `X-Request-Id`: 1 to 128 URL-safe
  characters. A client MAY send its own value; a server MAY honor it only when
  it has that shape, otherwise the server generates a new one.

`docs/conventions.md` defines the transport rules that produce these responses.
A non-JSON error, such as a proxy failure, is outside this contract.

## 2. REST error codes

| Code | Status | Meaning | Typical client action |
|---|---|---|---|
| `invalid_request` | 400 | Malformed, missing, or contradictory field | Fix the request; do not retry unchanged |
| `invalid_cursor` | 400 | Cursor is expired, unknown, or does not match the query | Restart pagination without a cursor |
| `method_not_allowed` | 405 | Method is not supported for the path | Fix the client; do not retry |
| `unauthorized` | 401 | Missing or unusable credentials | Authenticate, then retry once |
| `invalid_signature` | 401 | Ed25519 signature does not verify | Fix the signature; do not retry unchanged |
| `challenge_expired` | 401 | Challenge expired, was used, or is unknown | Request a new challenge |
| `token_expired` | 401 | Access or refresh token expired | Refresh, then retry once |
| `token_revoked` | 401 | Token was revoked or refresh reuse was detected | Re-authenticate |
| `forbidden` | 403 | Authenticated but not permitted | Do not retry automatically |
| `registration_closed` | 403 | Nest does not allow new accounts | Show a closed-registration message |
| `invalid_invite` | 403 | Invite is unknown, expired, exhausted, or revoked | Do not retry |
| `not_found` | 404 | Resource does not exist or is hidden | Do not retry; hidden resources deliberately look absent |
| `not_registered` | 404 | Public key has no account on this nest | Create the account once, then verify |
| `already_registered` | 409 | Public key already has an account | Authenticate with `/auth/verify` |
| `username_taken` | 409 | Username is already in use on this nest | Ask the user for another name |
| `conflict` | 409 | State conflict, including moderation and deletion rules | Re-read state before retrying |
| `nonce_conflict` | 409 | Idempotency nonce reused with different content | Generate a new nonce for a new message |
| `payload_too_large` | 413 | Body or upload exceeds the limit | Reduce the payload |
| `unsupported_media_type` | 415 | Content type is not accepted | Send an accepted content type |
| `verification_failed` | 422 | Flock could not verify a nest well-known document | Fix the nest document or signature, then retry |
| `rate_limited` | 429 | Rate limit exceeded | Honor `Retry-After`, then back off |
| `internal` | 500 | Unexpected server failure | Retry with backoff; report with the request ID |
| `unavailable` | 503 | Temporary unavailability | Retry with backoff |
| `voice_unavailable` | 503 | Voice is disabled, at capacity, or the SFU is unavailable | Hide voice UI or retry with backoff |

The table is not exhaustive. v1 adds codes; it never removes or renames one.
Clients MUST handle unknown codes through the HTTP status and the generic
behavior for that status. The specific status values are part of the contract:
a server MUST NOT return a known code with a different status than the table
lists.

## 3. `details` shapes

These are the known v1 detail shapes. All are objects, all keys are optional
unless stated, and unknown keys MUST be ignored.

| Code | Known detail keys |
|---|---|
| `invalid_request` | `field` (string, request path), `reason` (string) |
| `invalid_cursor` | `parameter` (string, one of `before`, `after`, `around`, `cursor`) |
| `registration_closed` | `invite_required` (boolean) |
| `conflict` | `resource` (string), `id` (string) |
| `nonce_conflict` | `message_id` (string, the original message) |
| `payload_too_large` | `max_bytes` (integer) |
| `unsupported_media_type` | `accepted` (array of strings) |
| `verification_failed` | `reason` (string), `url` (string) |
| `rate_limited` | `retry_after` (integer seconds) |
| `voice_unavailable` | `reason` (string) |

Known `verification_failed.reason` values are `fetch_failed`,
`schema_invalid`, `identity_mismatch`, and `signature_invalid`. Known
`voice_unavailable.reason` values are `disabled`, `capacity`, and
`sfu_unavailable`. Both sets are open; clients MUST use the code, status, and
generic recovery action rather than requiring a known reason.

`details` MUST NOT contain access tokens, refresh tokens, private keys,
signatures, challenge values, TURN credentials, SDP bodies, or invite codes.
A `url` in `verification_failed` is the public nest URL already supplied by the
client.

## 4. Rate limits

- Rate-limited responses use `429 rate_limited`.
- Servers SHOULD send `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and
  `X-RateLimit-Reset` (Unix epoch seconds, UTC) on all REST responses.
- A `429` MUST include `Retry-After` in seconds and SHOULD include
  `error.details.retry_after` with the same integer.
- Clients MUST honor `Retry-After` before retrying and SHOULD use exponential
  backoff with jitter for repeated failures.
- Gateway heartbeat behavior is the gateway liveness limit; application
  messages are additionally subject to the per-user limits in
  `docs/gateway.md`.

## 5. Gateway close codes

The close reason is a human-readable UTF-8 string of at most 123 bytes. It is
diagnostic only and is not a stable API. Unknown `4xxx` codes are treated as
non-retryable until the client has re-authenticated or upgraded.

### 5.1 Standard WebSocket codes

| Code | Meaning | Client action |
|---|---|---|
| `1000` | Normal closure | Do not automatically reconnect unless the user asked |
| `1001` | Gateway going away | Reconnect with backoff |
| `1009` | Message too large | Fix the payload; do not retry unchanged |
| `1011` | Gateway internal error | Reconnect with backoff |

### 5.2 Application close codes

| Code | Meaning | Client action |
|---|---|---|
| `4000` | Invalid payload, malformed `VOICE_SIGNAL`, or unknown client opcode | Fix the client; do not tight-loop |
| `4001` | Unsupported gateway version | Upgrade or disconnect |
| `4002` | Missing, invalid, or expired token | Refresh the REST token, then reconnect |
| `4003` | Authenticated but forbidden | Do not retry automatically |
| `4004` | `IDENTIFY` timeout | Reconnect with backoff |
| `4008` | Heartbeat timeout | Reconnect with backoff and resume |
| `4009` | Gateway or voice-signaling rate limit exceeded | Back off for at least 10 seconds |
| `4010` | Session revoked | Re-authenticate through REST |
| `4011` | Gateway shutting down | Reconnect with backoff |

The lifecycle rules and the conditions that produce each close code are in
`docs/gateway.md`.

## 6. `VOICE_SIGNAL` error codes

`VOICE_SIGNAL` errors travel in-band in the `d` object with `type: "error"`.
They are not REST errors and do not close the gateway connection by themselves.

| Code | Meaning | Typical action |
|---|---|---|
| `invalid_sdp` | SDP is malformed or lacks a required profile element | Re-offer with valid SDP |
| `invalid_candidate` | ICE candidate is malformed | Discard the candidate |
| `unknown_session` | Session ID is unknown or belongs to another user | Leave or join again |
| `session_expired` | Session ended or was replaced | Leave or join again |
| `negotiation_conflict` | Client offered while the server had an outstanding offer | Roll back, answer, then retry |
| `unsupported_media` | Offer requests media the nest cannot accept | Re-offer without it or leave |
| `rate_limited` | Too many signals in a short window | Back off and retry |
| `internal` | Server failed to apply the signal | Leave or join again |

`fatal` is authoritative. A fatal error ends the voice session; the client MUST
close its PeerConnection and leave or join again. A non-fatal error leaves the
session usable. Unknown codes are handled according to `fatal`. The signaling
lifecycle and perfect-negotiation rules are in `docs/media.md`.

## 7. Additive and unknown behavior

- v1 never removes or renames a REST code, close code, or signaling code.
- New codes are additive. Clients MUST treat an unknown REST code according to
  its HTTP status, an unknown close code as non-retryable, and an unknown
  signaling code according to `fatal`.
- Servers MUST NOT invent a code with an existing name and different meaning.
  A semantic change requires a new code or a new protocol version.
- Error messages and close reasons are not stable API. Clients MUST NOT parse
  them.
