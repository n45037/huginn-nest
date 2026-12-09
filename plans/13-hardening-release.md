# N13 — Hardening and release

Status: in progress
Goal: Make the nest operable and shippable: private metrics and pprof admin,
backup/restore with integrity checks, a security-header pass, reproducible
release artifacts, and the upgrade/compatibility documentation.
Prerequisites: N01–N12 complete.
Read first: `docs/PLAN.md` §10 and §14, `docs/security.md`,
`docs/deployment.md`, `internal/http`, `internal/store`, `Makefile`, `Dockerfile`.

## Tasks (5 max)

- [x] Task 1 — metrics and admin listener
  - `internal/metrics`: Prometheus registry, HTTP request counters/histograms,
    nest/gateway/Lua/voice gauges, Go/process collectors, build info.
  - `internal/admin`: separate Fiber listener bound to loopback by default,
    bearer-token middleware, `/metrics`, and optional `/debug/pprof/*`.
  - `[admin]` TOML/env config with validation; no admin routes on the public
    listener.
  - Runtime wiring and shutdown.
- [x] Task 2 — backup, restore, and integrity
  - `internal/backup`: consistent SQLite `VACUUM INTO` snapshot plus attachments
    and a manifest in a 0600 tar.gz; verified, traversal-safe extraction.
  - `nest backup <archive>`, `nest restore <archive> --into <dir>`,
    `nest db integrity`, and migration status output.
  - Store helpers for snapshot, integrity check, foreign-key check, applied
    migrations, and metrics counts.
- [ ] Task 3 — security hardening
  - Security headers on every public response.
  - Review and test body limits, upload validation, auth no-store behavior,
    gateway payload limits, and absence of outbound fetches.
  - Add regression tests for headers, oversized bodies, and traversal-safe
    uploads.
- [ ] Task 4 — release workflow
  - `.goreleaser.yaml` for linux/darwin/windows amd64/arm64 with version
    ldflags, archives, checksums, and changelog.
  - Tag-triggered release workflow that runs `make check` and GoReleaser;
    Docker build remains reproducible and non-root.
  - `CHANGELOG.md`, compatibility matrix, and upgrade guide.
- [ ] Task 5 — docs and verification
  - `docs/operations.md` or equivalent for metrics, admin, backup/restore, and
    release verification.
  - Update README, architecture, security, deployment, PLAN, example config,
    and `.env.example`.
  - Verify `make check`, `go test -race ./...`, `make spec-check`,
    `git diff --check`, a release snapshot, and a real-binary
    metrics/admin/backup/restore smoke test.

## Acceptance criteria

- The public listener exposes no metrics, pprof, or admin routes.
- The admin listener refuses non-loopback binds without a bearer token.
- `/metrics` serves valid Prometheus text with build, HTTP, nest, gateway, Lua,
  and voice series.
- A backup can be verified and restored into an empty data directory; the
  restored nest starts, migrates to the same version, and passes
  `PRAGMA integrity_check`/`foreign_key_check`.
- Archive extraction rejects absolute paths, `..`, and symlinks.
- Security headers are present on public responses and absent from auth token
  bodies/caches.
- Release artifacts build from a clean checkout with the version injected.

## Verification

- `make check`
- `go test -race ./...`
- `make spec-check`
- `git diff --check`
- `goreleaser release --snapshot --clean` (if installed)
- `docker build -t huginn-nest:n13 .`
- Real-binary smoke: start with admin enabled, scrape `/metrics`, run
  `nest backup`, restore into a fresh directory, start it, and call
  `/readyz`.

## Stop rule

This is the final nest chunk. Update `docs/PROGRESS.md` with the complete
hand-off and do not invent new features.
