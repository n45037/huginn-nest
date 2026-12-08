# ADR 0007 — One error envelope and request IDs

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Four repositories implement the same API. Ad-hoc error strings would make
client behavior inconsistent and hide whether a failure is retryable. Support
and logs also need a correlation value that is not a credential.

## Decision

- Every non-2xx JSON response uses
  `{ "error": { "code", "message", "details", "request_id" } }`.
- `code` is a stable lowercase snake_case token. `message` is diagnostic only.
  `details` is an object or null with a per-code shape. Unknown detail keys are
  ignored.
- Every response carries `X-Request-Id`, 1–128 URL-safe characters. The error
  envelope repeats it in `error.request_id`.
- The canonical REST, gateway close-code, and `VOICE_SIGNAL` catalogs live in
  [Errors](../errors.md). v1 never removes or renames a code.
- Unknown REST codes are handled by HTTP status; unknown close codes are
  non-retryable; unknown signaling codes follow `fatal`.

## Consequences

- Clients can switch on stable codes but must tolerate additive codes.
- Request IDs correlate logs without authenticating anything.
- Error messages can change without a compatibility event.
- A proxy or transport failure outside the JSON contract is not covered by the
  envelope and must be handled by generic status behavior.

## References

- [Errors](../errors.md)
- [Protocol conventions: errors](../conventions.md)
- [Common error schema](../../schemas/common/error.yaml)
