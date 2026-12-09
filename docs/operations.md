# Operations

This page covers the private admin listener, metrics, backup/restore, integrity
checks, and release verification. Deployment and TLS live in
`docs/deployment.md`; upgrades live in `docs/upgrade.md`.

## Admin listener

Metrics and pprof are **not** exposed on the public API listener. Enable a
separate listener:

```toml
[admin]
enabled = true
host = "127.0.0.1"
port = 9090
token = ""          # required when host is not loopback
pprof = false
```

Environment: `HUGINN_ADMIN_ENABLED`, `HUGINN_ADMIN_HOST`,
`HUGINN_ADMIN_PORT`, `HUGINN_ADMIN_TOKEN`, `HUGINN_ADMIN_PPROF`.

- The listener defaults to `127.0.0.1:9090` and is disabled.
- Binding a non-loopback host without a token is a configuration error.
- When a token is set, every admin request needs
  `Authorization: Bearer <token>`.
- `pprof` is a separate opt-in even when metrics are enabled.
- Keep the admin port off the public internet; scrape it from the same host or
  a private network.

```bash
curl -fsS http://127.0.0.1:9090/metrics
curl -fsS -H "Authorization: Bearer $HUGINN_ADMIN_TOKEN" \
  http://127.0.0.1:9090/metrics
```

## Metrics

The registry includes Go/process collectors plus:

| Series | Type | Meaning |
|---|---|---|
| `nest_build_info{version,spec_version}` | gauge | Always 1; build identity |
| `nest_http_requests_total{method,route,status}` | counter | Public requests after middleware |
| `nest_http_request_duration_seconds{method,route}` | histogram | Public latency |
| `nest_http_in_flight_requests` | gauge | Requests currently served |
| `nest_messages` | gauge | Stored messages |
| `nest_attachments` | gauge | Attachment metadata rows |
| `nest_pending_file_deletions` | gauge | Files waiting for cleanup |
| `nest_gateway_sessions` | gauge | Active gateway sessions |
| `nest_gateway_online` | gauge | Online users |
| `nest_lua_scripts` | gauge | Enabled scripts loaded |
| `nest_lua_events_dropped_total` | counter | Queue drops |
| `nest_lua_runs_total` | counter | Sandbox invocations |
| `nest_lua_failures_total` | counter | Sandbox errors/limits |
| `nest_voice_participants` | gauge | Voice participants |
| `nest_voice_channels` | gauge | Voice channels in use |
| `nest_voice_rtp_audio_packets_total` | counter | Forwarded audio RTP packets |
| `nest_voice_rtp_video_packets_total` | counter | Forwarded video RTP packets |
| `nest_metrics_scrape_errors_total` | counter | Failed source reads during scrape |

Routes use Fiber route patterns, not raw paths, so cardinality stays bounded.

Suggested alerts:

- `nest_pending_file_deletions` growing without bound.
- `rate(nest_lua_failures_total[5m])` above zero for a script you expect to be
  healthy, or `nest_lua_events_dropped_total` increasing.
- `nest_messages` not decreasing after enabling retention.
- `/readyz` failing; `nest_http_requests_total{status="5xx"}` rising.
- `nest_metrics_scrape_errors_total` increasing (database or source trouble).

## Profiling

Set `admin.pprof = true` to mount `/debug/pprof/` on the admin listener. Profiles
can pause the process briefly; keep the listener private and turn pprof off when
not debugging.

```bash
go tool pprof http://127.0.0.1:9090/debug/pprof/heap
go tool pprof http://127.0.0.1:9090/debug/pprof/profile?seconds=30
```

## Backup

```bash
nest backup /secure/backups/nest-$(date +%F).tar.gz
```

The archive contains:

- a consistent SQLite snapshot (`VACUUM INTO`, not a copy of a live WAL);
- `nest_ed25519.key` (required);
- `auth_ed25519.key` when present;
- every attachment file under `attachments/`;
- a manifest with version, spec version, sizes, and SHA-256 hashes.

The archive is written with mode 0600 and the target must not already exist.
**It contains private keys and message attachments.** Store it like the data
directory, encrypt it at rest, and never attach it to a bug report.

## Restore

Stop the nest first. Restore into an empty or non-existent data directory:

```bash
nest restore /secure/backups/nest-2026-12-09.tar.gz --into /srv/huginn/data
```

`restore` verifies the archive framing, every manifest hash, and rejects
absolute paths, `..`, symlinks, duplicate entries, and oversized files before
extracting to a sibling temporary directory and renaming it into place. It
refuses a non-empty target.

Then start the nest with `HUGINN_DATA_DIR=/srv/huginn/data`. It applies any
pending migrations and serves with the restored identity. Check:

```bash
curl -fsS http://127.0.0.1:8080/readyz
nest db status
nest db integrity
```

## Integrity and migrations

```bash
nest db status
nest db integrity
```

- `status` compares embedded migrations with `schema_migrations` and marks
  pending versions.
- `integrity` runs `PRAGMA integrity_check` and `PRAGMA foreign_key_check`;
  it prints `integrity ok` and `foreign_keys ok` only on a clean database.
- Migrations are forward-only. See `docs/upgrade.md` for rollback by restore.

## Release verification

Release artifacts are built by GoReleaser and Docker:

```bash
nest version
curl -fsS http://127.0.0.1:9090/metrics | grep nest_build_info
sha256sum -c checksums.txt   # from the GitHub release archive
docker build -t huginn-nest:verify .
```

The release workflow runs `make check` before publishing, builds
linux/darwin/windows amd64/arm64 binaries, writes `checksums.txt`, and pushes
`linux/amd64` and `linux/arm64` images to GHCR. `docs/compatibility.md` records
the protocol and schema versions for the release.
