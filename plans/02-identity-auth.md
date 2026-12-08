# N02 — Identity and auth

Status: complete
Goal: adopt the pinned protocol snapshot and implement the v1 identity flow:
challenge, registration, verification, token rotation, logout, auth middleware,
rate limits, and auth audit events.
Prerequisites: N01 complete; `make check` green; `huginn-protocol` has published
`1.0.0-rc.1` (`spec-v1.0.0-rc.1`).
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/conventions.md` section 7, `spec/openapi/nest.v1.yaml` auth operations.

## Scope notes

- The wire contract is `spec/`. Do not invent fields, error codes, or headers.
- Invites are owned by N06. N02 supports `registration = "open" | "closed"`; any
  invite redemption semantics land with the invite table. A closed nest returns
  `403 registration_closed` with `details.invite_required = true`.
- Gateway authentication is N04. N02's middleware is REST-only.
- `PATCH /api/v1/users/@me` and member listing are not part of N02. N02 ships
  `GET /api/v1/users/@me` as the protected identity proof.

## Tasks (5 max)

- [x] **Task 1 — Vendor the pinned protocol and align meta responses.**
  - Copy the complete `huginn-protocol` `1.0.0-rc.1` snapshot into `spec/`, including `docs/`, `manifest.json`, and `LICENSE`; record `SPEC_VERSION`, source tag, source commit, and manifest SHA-256 in `SPEC_SOURCE`.
  - Change `make sync-spec` to copy the entire snapshot, not just contract directories, and refuse a missing/unsafe snapshot.
  - Serve `/.well-known/huginn` with the normative `WellKnownDocument` shape; keep `/.well-known/huginn-nest.json` as a deprecated alias.
  - Reshape `GET /api/v1/nest` to `NestInfo` (`nest`, `stats`, `features`, `limits`, `api_versions`, `gateway_versions`).
  - Fix the shared error envelope: always emit `details` (null when empty), use `internal` for 500, map 413/415/422, and keep `request_id` equal to the `X-Request-Id` header.
  - Add the `Huginn-Spec-Version` response header and reject client request IDs longer than 128 characters or containing non-URL-safe bytes.
  - Add tests for both meta documents, the error envelope, spec header, and request-ID validation.

- [x] **Task 2 — Auth schema, store, and configuration.**
  - Migration `0002_auth.sql`: `users`, `auth_challenges`, `auth_token_families`, `refresh_tokens`, and `auth_audit`, with foreign keys and indexes.
  - Store methods for challenge creation/consumption, atomic user registration, user lookup by ID/public key, session creation, refresh rotation/reuse detection, logout revocation, principal lookup, and audit insertion. Parameterized SQL only.
  - Generate or load a dedicated Ed25519 auth signing key at `data/auth_ed25519.key` (0600) and persist the JWT issuer as the nest ID.
  - Config: `public_url`; `[auth]` registration mode, access/refresh/challenge TTLs, and rate-limit values, with `HUGINN_*` overrides and validation. Update `nest.example.toml` and `.env.example`.
  - Tests: migration idempotence, unique key/username constraints, challenge single-use and expiry, refresh rotation, reuse revoking the family, and audit rows.

- [x] **Task 3 — Challenge, registration, and verification.**
  - `POST /api/v1/auth/challenge`: validate the raw 32-byte base64url public key, issue 32 random bytes with a 60-second TTL, return `nest_id`, `challenge`, `expires_at`.
  - `POST /api/v1/auth/register`: verify the Ed25519 signature over the canonical `HUGINN-AUTH-V1\n<nest_id>\n<challenge>` bytes, atomically consume the challenge and create the account, enforce username rules and uniqueness, honor open/closed registration, and return `201` with a token pair.
  - `POST /api/v1/auth/verify`: verify an existing account's signature, consume the challenge, and return a token pair.
  - Issue short-lived EdDSA JWT access tokens (issuer nest ID, subject user ID, family claim) and opaque rotating refresh tokens stored only as SHA-256 hashes.
  - Return `Cache-Control: no-store` on every auth response and a `UserSummary` in the token pair.
  - Tests: successful register/verify, invalid signature, replay of a consumed challenge, expired challenge, wrong key, `already_registered`, `username_taken`, `registration_closed`, and banned users.

- [x] **Task 4 — Refresh, logout, middleware, and rate limits.**
  - `POST /api/v1/auth/refresh`: rotate in one transaction, invalidate the old token immediately, return `401 token_revoked` and revoke the family on reuse, and return `401 token_expired` for expired tokens.
  - `POST /api/v1/auth/logout`: revoke the presented refresh token and always return `204`, including unknown/expired/already-revoked tokens.
  - Bearer middleware: parse only `Authorization: Bearer`, validate signature/issuer/expiry, reject revoked families and banned users, and expose a principal to handlers without trusting client claims.
  - `GET /api/v1/users/@me` returns the authenticated `UserProfile`.
  - In-memory fixed-window rate limits for challenge, verify, and register keyed by source and public key, returning `429 rate_limited` with `Retry-After` and `details.retry_after`.
  - Auth audit events for challenge, register, verify, refresh (including reuse), logout, and rate-limit rejections; never store tokens, signatures, challenges, or IP addresses.
  - Tests: rotation, reuse revoking the family, expired/revoked access tokens, missing/malformed bearer, banned user, `@me`, and rate limiting.

- [x] **Task 5 — End-to-end tests, docs, and hand-off.**
  - Add an HTTP-level auth flow test that registers, calls `/users/@me`, refreshes, reuses the old refresh token, and proves the family is revoked.
  - Run `go test -race ./...` and `make check`; keep fixture-compatible errors and timestamps.
  - Document the auth flow, key files, operator configuration, token recovery/loss behavior, and rate limits in `docs/auth.md`, `docs/security.md`, and `docs/deployment.md`.
  - Update `README.md`, `docs/PLAN.md` chunk status, and `docs/PROGRESS.md` with a complete hand-off.

## Acceptance criteria

- The vendored snapshot matches `huginn-protocol` `1.0.0-rc.1` and the recorded manifest hash; no `spec/` file is hand-edited.
- Every auth field, path, error code, and status matches the pinned OpenAPI and error catalog.
- A public key registers once per nest; later sessions use challenge/verify.
- Challenges are 60 seconds, single-use, and bound to key and nest.
- Refresh tokens rotate on every use; reuse revokes the whole family.
- Access tokens are JWTs signed with a dedicated key, but the wire contract stays opaque to clients.
- Auth responses are `Cache-Control: no-store`; logs and audit rows never contain credentials.
- Rate limits apply to challenge, verify, and register.
- Every new source file carries the AGPL header.
- `make check` and `go test -race ./...` are green.

## Verification

```bash
make check
go test -race ./...
node ../protocol/scripts/contract-check.mjs --spec ./spec   # when the sibling protocol repo is available
git diff --check
```

Results on 2026-12-08:

- `make check`: green.
- `go test -race ./...`: green.
- `make spec-check`: contract check passed, manifest verified.
- Docker image built and started; health, well-known, and auth-key files verified.
- Real-binary smoke test: register → `@me` → refresh → reuse → family revoked → logout idempotent.

## Stop rule

Do not start N03. Update `docs/PROGRESS.md` with a complete hand-off and stop.
