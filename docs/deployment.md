# Deployment — Huginn Nest

The nest is one Go binary plus a data directory. SQLite stores all state, and
the Ed25519 nest key lives beside it. TLS is terminated by a reverse proxy; the
binary serves plain HTTP on a private interface.

## Local compose

```bash
cp .env.example .env
docker compose up -d --build
curl -fsS localhost:8080/healthz
curl -fsS localhost:8080/readyz
curl -fsS localhost:8080/.well-known/huginn
```

The stack has one `nest` service. State lives in the `nest-data` volume, mounted
at `/data`. The container runs as an unprivileged `nest` user. The default
values in `.env.example` are development-only.

Without Docker:

```bash
go run ./cmd/nest serve
```

The binary creates `./data` with mode 0700 and the database, WAL, SHM, and nest
key with mode 0600.

## Voice and video media ports

Voice and video are enabled by default. v1 uses WebRTC UDP (with ICE-TCP
fallback) between clients and the embedded SFU, so the container and firewall
must expose the configured UDP range in addition to HTTP:

```dotenv
HUGINN_MEDIA_UDP_PORT_MIN=50000
HUGINN_MEDIA_UDP_PORT_MAX=50100
HUGINN_MEDIA_PUBLIC_IP=203.0.113.7
```

```bash
# Host firewall example (nftables/ufw vary):
# allow 50000-50100/udp from the internet
```

`compose.yaml` publishes the same range. Behind 1:1 NAT set `public_ip` to the
external address so host candidates are reachable. For clients beyond a
symmetric NAT, run coturn with `use-auth-secret` and set `turn_urls`,
`turn_secret`, and optionally `turn_credential_ttl`; the nest generates
per-session credentials and never logs them. See `docs/voice.md` and
`docs/video.md`.

Video adds bandwidth but no new ports. Size the UDP range for the expected
participant count and account for one selected simulcast layer per subscriber
per source. Disable video while keeping voice:

```toml
[media]
enabled = true
video_enabled = false
```

This leaves `features.video` false and `media.video_codecs` empty; the SFU
remains audio-only.

Disable voice and video on a nest that cannot expose UDP:

```toml
[media]
enabled = false
```

The API stays up and voice endpoints return `503 voice_unavailable`.

## Data directory

```text
data/
  nest.db              SQLite database (WAL, incremental auto-vacuum)
  nest.db-wal          WAL file while the server runs
  nest.db-shm          shared-memory index while the server runs
  nest_ed25519.key     nest identity key, PKCS#8 DER, mode 0600
  auth_ed25519.key     access-token signing key, PKCS#8 DER, mode 0600
  attachments/         attachment files, opaque names, mode 0600
```

Back up the whole directory. Never commit it, copy it into the image, or expose
it through the reverse proxy. Losing `nest_ed25519.key` changes this nest's
identity; losing `auth_ed25519.key` invalidates existing sessions; losing
`nest.db` loses the community.

## Backup and restore

The supported path is the built-in verified archive:

```bash
nest backup "backups/nest-$(date +%Y%m%d-%H%M%S).tar.gz"
```

It takes a consistent SQLite snapshot with `VACUUM INTO` (safe while the server
is running), includes `nest_ed25519.key`, `auth_ed25519.key` when present, and
every attachment, and records SHA-256 hashes in a manifest. The archive is 0600
and **contains private keys and message data**; encrypt it at rest and keep it
outside the repository.

Restore only while the nest is stopped, into an empty or non-existent data
directory:

```bash
nest restore "backups/nest-YYYYmmdd-HHMMSS.tar.gz" --into /srv/huginn/data
```

`nest restore` verifies every entry, rejects traversal/symlinks/duplicates, and
refuses non-empty targets. Then start the nest and run `nest db integrity`. See
`docs/operations.md` and `docs/upgrade.md`.

Manual file copies are a fallback only: stop the server first and copy the whole
data directory, because a plain copy of `nest.db` can miss WAL content.

### Compose named volume

`compose.yaml` stores state in the `huginn-nest_nest-data` volume. Archive it
while the nest is stopped:

```bash
mkdir -p backups
docker compose stop nest
docker run --rm \
    -v huginn-nest_nest-data:/data:ro \
    -v "$PWD/backups:/backup" \
    alpine:3.22 \
    tar -C /data -czf "/backup/nest-$(date +%Y%m%d-%H%M%S).tar.gz" .
docker compose start nest
```

Restore into a fresh volume before the nest starts, preserving the image's
`nest` user ownership (UID 100/GID 101 in the packaged image):

```bash
docker compose down
docker volume rm huginn-nest_nest-data
docker volume create huginn-nest_nest-data
docker run --rm \
    -v huginn-nest_nest-data:/data \
    -v "$PWD/backups:/backup:ro" \
    alpine:3.22 \
    sh -c 'tar -C /data -xzf /backup/nest-YYYYmmdd-HHMMSS.tar.gz \
        && chown -R 100:101 /data && chmod 0700 /data'
docker compose up -d
```

Test restores regularly. Keep backups outside the repository and encrypt them
at rest. Always back up `nest_ed25519.key` and `auth_ed25519.key` with the
database.

## Upgrades and migrations

Embedded migrations are forward-only and run automatically at startup before
the HTTP listener starts. Never edit an applied migration; add a new file.

1. Back up the data directory.
2. Replace the binary or image with the new version.
3. Start the nest and confirm `/readyz` and the startup logs.
4. Rollback means stopping the nest, restoring the backup, and running the
   previous binary. There are no down migrations.

Migration `0001_init` creates the database with `auto_vacuum=INCREMENTAL`. The
nest refuses to start if an existing database was created without it. Convert a
legacy database once while the server is stopped:

```bash
sqlite3 data/nest.db "PRAGMA auto_vacuum=INCREMENTAL; VACUUM;"
```

`VACUUM` can take a long time and needs free disk space; it is an explicit admin
action, never part of a request.

`0002_auth` and `0003_rooms_channels` apply automatically before the listener
starts. On an existing N02 nest, `0003` promotes the earliest account to owner.
The first start of a fresh nest creates the default `Welcome` room with
`general` (text) and `General` (voice) channels once; deleting them does not
recreate them. `0008_retention` seeds retention settings and backfills the
message count before adding the insert/delete triggers.

## TLS and reverse proxy

Terminate TLS at Caddy, nginx, or another proxy and forward to the nest's
loopback or private address. Example Caddy site block:

```caddyfile
nest.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080
}
```

Requirements:

- HTTPS only for the public listener; redirect plain HTTP at the proxy.
- Set request and response size limits at the proxy as well as in the app.
- Forward WebSocket upgrades; the gateway shares the HTTP listener.
- Do not expose the data directory, SQLite, or admin surfaces publicly.
- Keep the proxy and container security patches current.

## Operations

- Health: `/healthz` is liveness and does not touch SQLite; `/readyz` pings the
  database and returns `503` when it is unreachable.
- Logs: JSON in production via `HUGINN_LOG_FORMAT=json`. Request logs include
  method, path, status, duration, and request ID, never tokens, bodies, query
  strings, or IP addresses.
- Shutdown: SIGTERM drains requests for up to `shutdown_timeout`, then closes
  the database.
- Configuration: TOML via `HUGINN_CONFIG`, overridden by `HUGINN_*` environment
  variables. Keep secrets out of committed files. Set `public_url` to the
  canonical HTTPS URL; it is advertised in `/.well-known/huginn`.
- Auth: `[auth]` controls open/invite/closed registration, token and challenge
  lifetimes, and rate limits. See `docs/auth.md`. The limiter keys on the direct
  peer address, so behind a proxy all clients share the proxy's bucket; size
  `rate_limit_per_minute` accordingly and do not blindly trust forwarded
  headers.
- Invites: invite-only nests are managed with `nest invite create`, `nest invite
  list`, and `nest invite revoke` on the same host and data directory as the
  server. Codes are printed once and stored only as hashes. See
  `docs/members.md`.
- Roles: `@everyone` is seeded with `VIEW_CHANNEL | SEND_MESSAGES`; owners create
  custom roles through the role API. Because the pinned contract has no
  role-assignment endpoint, use `nest member role add/remove <user_id>
  <role_id>` on the server host. Assignment changes are audited but do not emit
  `member.update` until a wire endpoint exists. See `docs/roles.md`.
- Attachments: files live under `data/attachments` with 0600 files and a 0700
  directory. The advertised limit is 25 MiB per file; uploads are rate-limited
  to 30 per member per minute. The cleanup worker retries file deletions and
  prunes unattached uploads after 24 hours. Back up the whole data directory,
  including attachments, and budget disk for both SQLite and files. See
  `docs/attachments.md`.
- Gateway: `[gateway]` controls heartbeat interval/timeout, identify timeout,
  resume window, and frame size. The reverse proxy must forward WebSocket
  upgrades on `/gateway/v1`; sessions are closed with `4011` on SIGTERM. See
  `docs/gateway.md`.
- Lua: off by default. Enable `[lua]` or `HUGINN_LUA_ENABLED=true` only if you
  intend to run owner-installed scripts. Manage them with `nest lua add`,
  `list`, `enable`, `disable`, `logs`, and `remove` on the same host and data
  directory as the server. Every invocation runs in a disposable child process
  with no environment, filesystem, or network access; the script acts as its
  owner and inherits that account's live permissions. Changes are picked up
  without a restart. Review scripts before installing them; `timeout_ms` and
  `memory_mb` bound each run. See `docs/lua.md`.
- Admin/metrics: disabled by default. Enable `[admin]` on `127.0.0.1:9090` (or
  set a long `HUGINN_ADMIN_TOKEN` before binding elsewhere) and scrape
  `/metrics` from the same host. `pprof` is a separate opt-in. The public
  listener never exposes admin routes. When enabled, the private listener also
  serves the flock operator page at `/flock`; reach it through an SSH tunnel and
  never publish it through the reverse proxy. See `docs/operations.md` and
  `docs/flock.md`.
- Nest metadata: the owner can update `name`, `description`, and `icon_url`
  through `PATCH /api/v1/nest`; null clears the description or icon. Once an
  owner edits metadata, it is persisted and is no longer overwritten from
  `HUGINN_NAME`/`HUGINN_DESCRIPTION` on restart. The well-known document and
  `GET /api/v1/nest` reflect the persisted values. Re-run `nest flock update`
  after a public metadata change so the directory snapshot stays current.
- Flock listing: the nest signs its own registration with
  `data/nest_ed25519.key`. Use `nest flock register|update|delete|status --url
  https://flock.example.com` or the private `/flock` page. `public_url` must be
  the exact canonical HTTPS URL the flock can fetch, and the host clock must be
  synchronized. A flock is optional; direct URLs and invites never depend on
  one. See `docs/flock.md`.
- Retention: off by default. The owner enables a global message cap through
  `PATCH /api/v1/nest/retention`; there is no TOML or environment setting.
  Eviction is asynchronous, deletes oldest messages first in batches, queues
  attachment files, emits `messages.pruned`, and runs incremental vacuum plus a
  WAL checkpoint after deleting. The limit is soft, not a security boundary.
  Monitor `/api/v1/nest/retention` and the logs for lag and for warnings that
  inserts are outpacing eviction. See `docs/retention.md`.

## Production checklist

- [ ] Set `HUGINN_ENV=production` and `HUGINN_LOG_FORMAT=json`.
- [ ] Set `public_url`/`HUGINN_PUBLIC_URL` to the canonical HTTPS URL.
- [ ] Review `[auth]` registration mode and rate limits for your community.
- [ ] For `registration = "invite"`, create the first invite before announcing
      the nest, and keep the code out of logs and chat history.
- [ ] Review the default `@everyone` role permissions and create custom roles
      before inviting members.
- [ ] Leave Lua disabled unless you are installing reviewed scripts; set
      conservative `timeout_ms` and `memory_mb` values when it is enabled.
- [ ] Budget disk for SQLite plus `data/attachments`, and include both in
      backups. Monitor the cleanup queue if uploads are frequent. If retention
      is enabled, monitor the retention count and lag; SQLite reclaims pages
      incrementally but does not necessarily shrink the file.
- [ ] Decide whether retention should be enabled and set a cap that matches the
      community's backup and disk budget before inviting members.
- [ ] Terminate TLS at the proxy and bind the nest to a private interface.
- [ ] Verify the data directory is 0700 and files inside are 0600.
- [ ] If discovery is wanted, set the canonical `public_url`, synchronize the
      clock, and register the nest with `nest flock register`. Keep the admin
      listener private; use an SSH tunnel for `/flock`.
- [ ] Schedule encrypted `nest backup` archives and test a `nest restore` into a
      disposable directory; the archive contains private keys.
- [ ] Back up before every upgrade; confirm migrations applied cleanly with
      `nest db status` and `nest db integrity`.
- [ ] Decide whether the private admin listener is needed; keep it loopback-only
      or token-protected and scrape `/metrics` from a private network.
- [ ] Monitor disk space; retention and the attachment cleanup worker reclaim
      storage, but SQLite free pages are reused rather than always returned to
      the filesystem.
- [ ] Confirm no `.env`, `nest.toml`, database, or key file is committed.
