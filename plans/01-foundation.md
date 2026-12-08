# N01 — Foundation and meta

Status: in progress
Goal: create a runnable Go/Fiber nest with SQLite, health and well-known endpoints, Docker packaging, CI, and the repo skeleton.
Prerequisites: none. This is the first chunk.
Read first: `AGENTS.md`, `docs/PLAN.md`, this file.

## Tasks (5 max)

- [x] **Task 1 — Go module and Fiber app.** Initialize the module, create `cmd/nest`, load TOML + env config, set up `log/slog`, add request IDs, recover middleware, and graceful shutdown. Bind to a configurable host/port.
- [x] **Task 2 — SQLite and migrations.** Open SQLite with `modernc.org/sqlite`, WAL, `busy_timeout`, `foreign_keys=ON`, and `auto_vacuum=INCREMENTAL` at creation. Add embedded forward-only migrations, a store interface, and the initial `nest_meta` and `nest_stats` tables.
- [x] **Task 3 — Meta endpoints.** Implement `/.well-known/huginn-nest.json`, `/healthz`, `/readyz`, and `/api/v1/nest`. Include nest ID, name, version, API/gateway versions, features, limits, and public key. Do not invent fields outside the protocol draft.
- [ ] **Task 4 — Packaging.** Add a multi-stage `Dockerfile`, `compose.yaml` with a persistent data volume, `.env.example`, and a short deployment note covering the data directory, backup, and reverse proxy/TLS.
- [ ] **Task 5 — CI and repo skeleton.** Add a Makefile (`dev`, `test`, `lint`, `check`, `sync-spec`), GitHub Actions for lint/test/build, `README.md`, `docs/architecture.md`, `docs/security.md`, `docs/deployment.md`, `spec/` placeholder with `SPEC_VERSION`, and `git init` with the initial commit.

## Acceptance criteria

- `go run ./cmd/nest` starts and serves the well-known, health, readiness, and nest meta endpoints.
- The SQLite file is created with WAL and incremental auto-vacuum enabled.
- `make check` is green.
- The Docker image builds and runs with a mounted data directory.
- The well-known response contains only protocol-defined fields, or a clearly marked draft placeholder.
- No secrets, private keys, or production data are committed.

## Verification

- `make check`
- `curl -fsS localhost:8080/healthz`
- `curl -fsS localhost:8080/api/v1/nest`
- `docker build -t huginn-nest:dev .`
- `docker compose up -d` and re-check health

## Stop rule

Do not start N02. Update `docs/PROGRESS.md` with a complete hand-off and stop.
