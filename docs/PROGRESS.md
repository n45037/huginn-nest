# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N02 identity and auth)

## Hand-off

- **Last session:** 2026-12-08 — completed N02 end to end.
- **Current chunk:** N02 — Identity and auth. **Status: complete.** Do not start N03 until a new session is instructed.
- **Next chunk:** N03 — Rooms and channels. Its file `plans/03-rooms-channels.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes against the sibling protocol checkout. The Docker image builds and starts; the container creates both 0600 keys and serves the well-known document. A real-binary smoke test covered challenge → register → `@me` → refresh → refresh reuse → family revocation → logout idempotence → well-known.
- **What works:**
  - Vendored `huginn-protocol` `1.0.0-rc.1` snapshot in `spec/` (318 files), source recorded in `SPEC_SOURCE`:
    - tag `spec-v1.0.0-rc.1`
    - commit `00e72be93f7aced3d29084d5a982696a52eae4ab`
    - manifest SHA-256 `6a09762d8d20739209ea94e11756774616f0623ee31f21b0957972ccbc153a5b`
  - `make sync-spec` copies the complete built snapshot and writes `SPEC_SOURCE`; `make spec-check` runs the protocol contract checker.
  - Normative `/.well-known/huginn` (`WellKnownDocument`), deprecated `/.well-known/huginn-nest.json` alias, and `GET /api/v1/nest` (`NestInfo` with member count and zero online).
  - Shared error envelope with always-present `details`, `internal` for 500, 413/415/422 mappings, request-ID consistency, and `Huginn-Spec-Version` on every response.
  - Request-ID hardening: client values must be 1–128 URL-safe characters; otherwise a new ID is generated.
  - Migration `0002_auth`: `users`, `auth_challenges`, `auth_token_families`, `refresh_tokens`, `auth_audit`.
  - Ed25519 challenge/registration/verify with canonical `HUGINN-AUTH-V1\n<nest_id>\n<challenge>` bytes, 60-second single-use challenges, key/nest binding, lowercase unique usernames, and atomic account creation.
  - Dedicated EdDSA JWT access tokens signed by `data/auth_ed25519.key`, opaque SHA-256-hashed refresh tokens, family rotation, reuse detection, and `Cache-Control: no-store`.
  - Refresh rotation, idempotent logout, bearer middleware, `GET /api/v1/users/@me`, banned-user rejection.
  - Fixed-window rate limits for challenge, verify, register, refresh, and logout, keyed by source and (for challenge/verify/register) public key.
  - `auth_audit` events for challenge, register, verify, refresh/reuse, logout, revoked-family/banned authorization failures, and rate-limit rejections. Missing/malformed/expired bearer tokens are rejected without an audit write. No credentials, signatures, challenges, or IP addresses are stored.
  - Audit retention/pruning is not implemented yet; the table grows with meaningful auth events only.
  - Config: `public_url` and `[auth]` settings, TOML + `HUGINN_*` overrides, validation. Example config and env files updated.
  - Docs: new `docs/auth.md`; updated architecture, security, deployment, README, PLAN, and this hand-off.
- **What is stubbed/broken:**
  - Invites are N06. `registration = "closed"` rejects every registration with `403 registration_closed`; `invite_code` is parsed but not redeemed. `invalid_invite` is not emitted yet.
  - `PATCH /api/v1/users/@me`, member listing, and member profiles are not implemented (later chunks).
  - Gateway authentication and sessions are N04. The gateway URL is advertised but no WebSocket listener exists yet.
  - Rooms, channels, messages, permissions, moderation, attachments, reactions, retention, voice, video, and Lua remain unimplemented.
  - The rate limiter is process-local and keyed on the direct peer address. Behind a proxy that does not preserve the client address, all clients share one bucket. No trusted-proxy config yet.
  - No session-management/revocation API. Logout revokes only the presented refresh token; a family is revoked when reuse is detected or the family row is removed manually.
  - `X-RateLimit-Limit`/`Remaining`/`Reset` headers are not emitted (protocol SHOULD, not MUST). `Retry-After` and `details.retry_after` are emitted.
  - Access-token `exp` is whole Unix seconds, so the effective lifetime can be up to one second shorter than the configured TTL.
  - GitHub remote `origin` is configured and `main` was pushed through N02. CI run `48140366694` passed (`make check` on Ubuntu with Go 1.27.x).
- **Next task:** materialize `plans/03-rooms-channels.md`, then start N03 task 1. N03 owns rooms, channels, ordering, default bootstrap, and owner-only CRUD. Reuse the auth principal and error envelope; do not add auth fields.
- **Traps:**
  - `data/nest_ed25519.key` is the nest identity/flock key. `data/auth_ed25519.key` signs access JWTs. They are distinct; never use one for the other.
  - A failed registration transaction rolls back the consumed challenge, so a duplicate-key or taken-username retry sees the same challenge. A successful verify consumes it immediately. This is intentional until the protocol clarifies failed-attempt consumption.
  - Logout revokes only the presented refresh token. The access token remains valid until expiry unless the family is revoked. Reusing a logged-out refresh token triggers family revocation.
  - Refresh reuse revokes the whole family, including the newest refresh token and all access tokens carrying that family claim.
  - All protocol timestamps must use `internal/protocol.FormatTimestamp` (exact milliseconds); `time.RFC3339Nano` will produce the wrong shape.
  - `GatewayVersion` is the bare numeric string `"1"` for `gateway.versions`; the path is `/gateway/v1`. `APIVersion` is `"v1"`.
  - The well-known schema requires `nest.description`/`icon_url` keys with `null` when unset, plus `software`, `api.base_url`, `gateway.url`, and `limits.attachment_mb`.
  - The error envelope must always include `details`, even when null. Do not restore `omitempty`.
  - Use Fiber v3's `c.Bind().Body(&dst)`; `c.BodyParser` does not exist.
  - Auth POST routes require `Content-Type: application/json` (charset is accepted) and return 415 otherwise.
  - `Authorization` parsing is strict: exactly two fields, `Bearer` case-insensitive. Do not accept tokens from query strings or cookies.
  - The auth limiter runs before signature checks on verify/register. A 429 is expected under repeated failures.
  - `make sync-spec` requires `huginn-protocol/dist/spec-snapshot` to exist; run `make snapshot` in the protocol repo first. Do not hand-edit `spec/`.
  - Do not log tokens, signatures, challenges, public keys, or IP addresses. Request logs intentionally omit them.
  - `auto_vacuum=INCREMENTAL` must be set before the first table; existing databases without it still fail startup. See `docs/deployment.md`.
  - SQLite store tests use temporary files; no external services.
  - `make check` does not run `make spec-check` because it requires the sibling protocol checkout and Node dependencies.
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Auth is challenge-signed; use a client or a small Ed25519 helper, not plain curl, to register.
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01/N02 commits.
- **Open questions / protocol gaps:**
  - Invite gate semantics: N02 supports open/closed only. The protocol's `invalid_invite` and single-use invite consumption require the N06 invite table. A closed nest currently rejects all registrations.
  - Should a failed registration (duplicate key, taken username) consume the challenge? The protocol says challenges are single-use but also that failed registration must not consume an invite. Current choice: transaction rollback preserves the challenge. Revisit with protocol guidance.
  - Should logout revoke the whole family or only the presented refresh token? Current: only the token, matching the OpenAPI wording. Reuse after logout then revokes the family.
  - Should access tokens be revoked immediately on logout? Current: no, they expire within the configured TTL; family revocation on reuse is the escape hatch.
  - Trusted-proxy/client-address configuration for rate limits is undefined. Options: Fiber trusted-proxy settings with an operator allowlist, or a config flag. Do not blindly trust `X-Forwarded-For`.
  - Auth signing-key rotation policy is operator-manual (delete the key to invalidate all sessions). A future admin command may make this explicit.
  - `X-RateLimit-*` header emission and distributed limits remain future work.
  - User key rotation is explicitly not v1; a lost user key means a new account.
  - PostgreSQL adapter timing and TURN defaults remain open from N01.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; `origin/main` synced through N02 |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init`, `0002_auth` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N02 run passed on `main` |
| Completed chunks | N01, N02 |
| Next chunk file | `plans/03-rooms-channels.md` not materialized |

## Session log

### 2026-12-08 — N02 identity and auth
- Vendored the complete `huginn-protocol` `1.0.0-rc.1` snapshot, recorded `SPEC_SOURCE`, changed `sync-spec` to copy the full snapshot, and added `make spec-check`.
- Replaced the provisional meta shapes with the normative well-known and `NestInfo` documents; fixed the error envelope, spec-version header, and request-ID validation.
- Added migration `0002_auth`, the auth store surface, dedicated auth signing key, and `[auth]`/`public_url` configuration.
- Implemented Ed25519 challenge, registration, and verification, plus EdDSA JWT access tokens and hashed rotating refresh tokens.
- Implemented refresh reuse detection, idempotent logout, bearer middleware, `GET /users/@me`, rate limits, and auth audit events.
- Added unit, store, HTTP, and race tests, then verified the flow against a running binary.
- Added `docs/auth.md` and updated architecture, security, deployment, README, and PLAN.
- Commits: `75f069c` protocol adoption, `17032f2` auth schema/store/config, `70e2788` challenge/register/verify, `c68751f` refresh/logout/middleware, `9e5e52a` docs/hand-off; pushed to `origin/main`.

### 2026-12-08 — N01 foundation
- Bootstrapped the Go module, Fiber app, config, slog logging, request IDs, recovery, and graceful shutdown.
- Added the SQLite store with WAL, busy timeout, foreign keys, incremental auto-vacuum, embedded migrations, and `nest_meta`/`nest_stats`.
- Added the persisted nest ULID identity and Ed25519 keypair.
- Added health, readiness, nest info, and well-known endpoints with tests.
- Added the non-root Dockerfile, compose stack, env example, and deployment notes.
- Added Makefile, golangci-lint config, CI, README, architecture/security docs, ADR-0001, spec placeholder, and AGPL license.
- Verified `make check`, Docker image build, container run with a persistent volume, and compose health.
- Commits: `375fae0` docs, `dd5a07a` bootstrap, `5195563` store/migrations, `c53053e` endpoints, `8993c7f` packaging, `cf2426c` tooling/CI/docs, `9eec80a` license headers.

### 2026-12-08 — bootstrap docs
- Wrote `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, and `plans/01-foundation.md`.
- No code, tests, or commits.

### 2026-12-08 — license headers
- Removed the AGPL "How to Apply" appendix from `LICENSE`; the file now carries the project notice and the AGPL terms only.
- Added the AGPL-3.0-or-later header to every Go, SQL, shell, Makefile, and Dockerfile source file. The change to `migrations/0001_init.sql` is comment-only; the migration body is unchanged.
- Documented the header requirement in `AGENTS.md` and added it to the definition of done.
- Verified `make check` is green after the change.
