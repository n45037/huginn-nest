# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (N01 foundation)

## Hand-off

- **Last session:** 2026-12-08 — implemented N01 foundation end to end.
- **Current chunk:** N01 — Foundation and meta. **Status: complete.** Do not start N02 until a new session is instructed.
- **Next chunk:** N02 — Identity and auth. Its file `plans/02-identity-auth.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). Docker image builds; `docker run` and `docker compose up -d --build` smoke tests passed with persistent data and healthy `/readyz`.
- **What works:**
  - `nest serve` (default) and `nest version`; graceful SIGTERM shutdown.
  - TOML + `HUGINN_*` config with validation; defaults in `nest.example.toml` and `.env.example`.
  - Fiber v3.7 app with request IDs, structured request logs, panic recovery, and the protocol error envelope.
  - SQLite via `modernc.org/sqlite` with DSN pragmas (`journal_mode=WAL`, `busy_timeout`, `foreign_keys=ON`, `auto_vacuum=INCREMENTAL`), 0700 data directory, 0600 database/WAL/SHM/key.
  - Embedded forward-only migrations applied at startup; `schema_migrations`, `nest_meta`, and `nest_stats` tables.
  - Pinned nest identity: `nst_` ULID in `nest_meta`, Ed25519 PKCS#8 key at `data/nest_ed25519.key` (0600, generated once).
  - `GET /healthz`, `GET /readyz` (503 when SQLite is unreachable), `GET /.well-known/huginn-nest.json`, `GET /api/v1/nest`.
  - Multi-stage Dockerfile (non-root, `CGO_ENABLED=0`), compose stack with persistent volume and health check.
  - Makefile (`dev`, `build`, `test`, `lint`, `check`, `sync-spec`, `tools`, `clean`), golangci-lint config, GitHub Actions CI, README, architecture/security/deployment docs, ADR-0001, spec placeholder, and AGPL-3.0 `LICENSE`.
- **What is stubbed/broken:**
  - No auth, identity verification, rooms, channels, gateway, messages, invites, roles, moderation, attachments, reactions, retention, voice, video, or Lua yet. All feature flags in the well-known document are `false`.
  - The well-known and `/api/v1/nest` shapes are provisional drafts pending protocol P01. Public key encoding (unpadded base64url), feature/limit key names, and canonical signing bytes are not confirmed.
  - `spec/` is an empty placeholder; `SPEC_VERSION` is `unreleased`. `make sync-spec` intentionally fails until `huginn-protocol` publishes `SPEC_VERSION`.
  - No rate limiting yet (planned with auth and gateway chunks).
  - No git remote is configured; commits are local only.
- **Next task:** materialize `plans/02-identity-auth.md`, then start N02 task 1. N02 must consume the pinned protocol when available; until then, record every wire-format gap instead of inventing fields. The nest keypair lives in `internal/nestkey`; do not confuse it with user identity keys added in N02.
- **Traps:**
  - `auto_vacuum=INCREMENTAL` must be set before the first table is created. An existing database without it fails startup; the one-time conversion (`PRAGMA auto_vacuum=INCREMENTAL; VACUUM;`) is documented in `docs/deployment.md`.
  - SQLite pragmas are in the DSN so every pooled connection gets them. Do not replace them with one-off `PRAGMA` statements.
  - The data directory is 0700; database, WAL/SHM, and nest key are 0600. Password/token tables must never widen those permissions.
  - Migrations run automatically at startup, are forward-only, and an applied file must never be edited. Rollback is restoring a backup and the previous binary.
  - Store tests use temporary SQLite files and need no external services; the package is safe to run in CI as-is.
  - `.gitignore` ignores `/data/`, `*.db*`, `.env`, and `nest.toml`; `.env.example` is explicitly committed.
  - Do not hand-edit `spec/`; use `make sync-spec`.
  - Fiber is v3, where `fiber.Ctx` is an interface. Import `internal/http` as `nesthttp` to avoid clashing with `net/http`.
  - Request logs intentionally omit IP addresses and query strings. Do not add `c.IP()` until a log retention policy exists.
  - golangci-lint is v2; config is `.golangci.yml`. Run `make tools` if it is missing.
  - Compose keeps the container port fixed at 8080; change the published host port with `HUGINN_PUBLISH_PORT`.
- **Commands:**
  - `make dev`, `make build`, `make test`, `make lint`, `make check`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn-nest.json`
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect the N01 commits.
- **Open questions / protocol gaps:**
  - Well-known and `/api/v1/nest` field names/shape, feature and limit keys, public key encoding, and canonical signing bytes must come from `huginn-protocol` P01/P02.
  - Should there be an explicit `nest migrate` command now that startup auto-migrates? Current decision: no; revisit if deploys need a separate migration step.
  - When does the PostgreSQL adapter land? v1.1 is the current assumption.
  - What is the default TURN story for operators behind NAT?
  - Lua runtime final choice after the N12 spike.

## Current state

| Item | State |
|---|---|
| Git repository | initialized, local commits only |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init` applied at startup |
| Nest identity key | generated under `data/`, 0600 |
| Protocol snapshot | placeholder, `SPEC_VERSION=unreleased` |
| Docker image | working (non-root, health check) |
| CI | workflow present, not yet run remotely |
| First chunk file | `plans/01-foundation.md` complete |
| Next chunk file | `plans/02-identity-auth.md` not materialized |

## Session log

### 2026-12-08 — N01 foundation
- Bootstrapped the Go module, Fiber app, config, slog logging, request IDs, recovery, and graceful shutdown.
- Added the SQLite store with WAL, busy timeout, foreign keys, incremental auto-vacuum, embedded migrations, and `nest_meta`/`nest_stats`.
- Added the persisted nest ULID identity and Ed25519 keypair.
- Added health, readiness, nest info, and well-known endpoints with tests.
- Added the non-root Dockerfile, compose stack, env example, and deployment notes.
- Added Makefile, golangci-lint config, CI, README, architecture/security docs, ADR-0001, spec placeholder, and AGPL license.
- Verified `make check`, Docker image build, container run with a persistent volume, and compose health.
- Commits: `375fae0` docs, `dd5a07a` bootstrap, `5195563` store/migrations, `c53053e` endpoints, `8993c7f` packaging, `cf2426c` tooling/CI/docs.

### 2026-12-08 — bootstrap docs
- Wrote `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, and `plans/01-foundation.md`.
- No code, tests, or commits.

### 2026-12-08 — license headers
- Removed the AGPL "How to Apply" appendix from `LICENSE`; the file now carries the project notice and the AGPL terms only.
- Added the AGPL-3.0-or-later header to every Go, SQL, shell, Makefile, and Dockerfile source file. The change to `migrations/0001_init.sql` is comment-only; the migration body is unchanged.
- Documented the header requirement in `AGENTS.md` and added it to the definition of done.
- Verified `make check` is green after the change.
