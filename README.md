# Huginn Nest

A self-hosted Huginn nest: a single-binary, Discord-like community server
written in Go with Fiber v3 and SQLite. The nest is authoritative for its own
identity, rooms, channels, messages, permissions, moderation, gateway events,
voice, video, and sandboxed Lua scripting.

**Status:** N14 integration feedback complete. The binary serves health,
readiness, nest info, the well-known document, the v1 auth flow, invite-only
registration, owner-editable nest metadata, user profiles, room/channel CRUD,
member list/lookup/nickname, role CRUD, channel messages, typing indicators,
attachment upload/download, reactions, owner-only retention settings, voice
roster/join/update/leave/moderation, and the WebSocket gateway at
`/gateway/v1` with heartbeats, resume, presence, member/role/reaction/prune/
room/channel/typing/voice dispatches, channel-audience filtering, and
`VOICE_SIGNAL`. Voice and video
media are Opus/VP8/VP9 RTP through an embedded Pion v4 SFU with ICE/TURN
configuration, simulcast layer selection, and screen-share forwarding. Lua
scripts run opt-in in a sandboxed child process with capability-gated message,
member, voice, command, storage, and logging hooks. A private admin listener
serves Prometheus metrics and optional pprof; `nest backup`/`restore` produce
verified archives of the database, keys, and attachments; `nest db` reports
migration status and SQLite integrity. SQLite, the nest identity and auth signing
keys, default community bootstrap, Docker packaging, GoReleaser releases, and CI
work. The nest signs and submits its own flock listings through the operator
CLI or the private admin page. The vendored protocol snapshot is pinned at
`1.0.0-rc.2`. Kick/ban/timeout endpoints, role assignment over HTTP, and a Lua
admin API are not in the pinned contract; they remain operator commands.

## Quick start

With Docker (single service, persistent volume):

```bash
cp .env.example .env
docker compose up -d --build
curl -fsS localhost:8080/healthz
curl -fsS localhost:8080/readyz
curl -fsS localhost:8080/.well-known/huginn
```

From source:

```bash
go run ./cmd/nest serve
```

For an invite-only nest, create the first invite before registering:

```bash
go run ./cmd/nest invite create --expires 168h --max-uses 1
```

The binary creates `./data` with mode 0700, the SQLite database with WAL and
incremental auto-vacuum, and `nest_ed25519.key` with mode 0600. Embedded
migrations run automatically at startup.

Configuration can also come from TOML: copy `nest.example.toml` to `nest.toml`
and set `HUGINN_CONFIG=nest.toml`. `HUGINN_*` environment variables override
TOML values.

## API (v1)

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Liveness; does not touch SQLite |
| GET | `/readyz` | Readiness; 503 when SQLite is unreachable |
| GET | `/.well-known/huginn` | Normative nest discovery document |
| GET | `/.well-known/huginn-nest.json` | Deprecated alias of the discovery document |
| GET/PATCH | `/api/v1/nest` | Public nest metadata; owner-only update |
| GET/PATCH | `/api/v1/users/@me` | Read or update the authenticated profile |
| GET | `/api/v1/users/{user_id}` | Read another member's profile |
| POST | `/api/v1/auth/challenge` | Issue a single-use Ed25519 challenge |
| POST | `/api/v1/auth/register` | Create an account and return a token pair |
| POST | `/api/v1/auth/verify` | Authenticate an existing account |
| POST | `/api/v1/auth/refresh` | Rotate a refresh token |
| POST | `/api/v1/auth/logout` | Revoke a refresh token |
| GET | `/api/v1/users/@me` | Authenticated user profile |
| GET/POST | `/api/v1/nest/rooms` | List or create rooms |
| GET/PATCH/DELETE | `/api/v1/nest/rooms/{room_id}` | Read, update, or delete a room |
| GET/POST | `/api/v1/nest/channels` | List or create channels |
| GET/PATCH/DELETE | `/api/v1/nest/channels/{channel_id}` | Read, update, or delete a channel |
| WS | `/gateway/v1` | v1 gateway: HELLO, IDENTIFY, READY, HEARTBEAT, DISPATCH |
| GET/POST | `/api/v1/channels/{channel_id}/messages` | List or create channel messages |
| POST | `/api/v1/channels/{channel_id}/typing` | Publish a rate-limited typing indicator |
| GET/PATCH/DELETE | `/api/v1/channels/{channel_id}/messages/{message_id}` | Read, edit, or delete a message |
| GET | `/api/v1/nest/members` | List members ordered by join time |
| GET/PATCH | `/api/v1/nest/members/{user_id}` | Read a member or update a nickname |
| GET/POST | `/api/v1/nest/roles` | List or create roles |
| GET/PATCH/DELETE | `/api/v1/nest/roles/{role_id}` | Read, update, or delete a role |
| POST | `/api/v1/channels/{channel_id}/attachments` | Upload a file |
| GET | `/api/v1/attachments/{attachment_id}` | Download a file with bearer auth |
| PUT/DELETE | `/api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me` | Add or remove your reaction |
| GET/PATCH | `/api/v1/nest/retention` | Read or update owner-only message retention |
| GET/POST/PATCH/DELETE | `/api/v1/channels/{channel_id}/voice` | Read the voice roster, join, update self state, or leave |
| PATCH | `/api/v1/channels/{channel_id}/voice/{user_id}` | Server-mute or server-deafen a participant |

Invite management and member role assignment are not in the pinned
`1.0.0-rc.2` contract. Use the local operator commands instead of inventing
endpoints:

```bash
nest invite create [--expires 168h] [--max-uses 1]
nest invite list [--limit 50]
nest invite revoke <invite_id>
nest member roles <user_id>
nest member role add <user_id> <role_id>
nest member role remove <user_id> <role_id>
nest lua add --name <name> --file <path> [--capabilities ...] [--enable]
nest lua list
nest lua enable <name|id>
nest lua disable <name|id>
nest lua logs [--limit 50] <name|id>
nest lua remove <name|id>
nest flock register --url https://flock.example.com
nest flock update --url https://flock.example.com
nest flock delete --url https://flock.example.com
nest flock status --url https://flock.example.com
nest backup <archive.tar.gz>
nest restore <archive.tar.gz> --into <empty-data-dir>
nest db status
nest db integrity
```

## Commands

```bash
make dev        # run the nest locally
make build      # build bin/nest
make test       # go test ./...
make lint       # go vet + golangci-lint
make check      # lint + test + build
make sync-spec  # refresh the pinned protocol snapshot
make spec-check # verify the vendored snapshot against the protocol repo
make tools      # install golangci-lint
```

`make sync-spec` vendors the complete built snapshot from
`huginn-protocol/dist/spec-snapshot` and records its manifest hash in
`SPEC_SOURCE`. Run `make snapshot` in the protocol repository first, or set
`PROTOCOL_REPO`/`PROTOCOL_SNAPSHOT` if the checkout is not a sibling directory.

## Repository layout

```text
cmd/nest/           CLI: serve, invite, member, version
internal/config/    TOML + HUGINN_* config
internal/http/      Fiber routes, middleware, handlers
internal/auth/      Ed25519 challenge, registration, invite gate, tokens, bearer auth
internal/domain/    Fiber-free rooms, channels, messages, members, and roles
internal/gateway/   WebSocket hub, sessions, heartbeat, resume, presence, events, audiences
internal/invite/    Invite code generation and hashing
internal/attachments/ Opaque file storage, upload validation, cleanup worker
internal/retention/ Retention settings service and async eviction worker
internal/media/     Voice/video sessions, Pion v4 SFU, RTP forwarding, VOICE_SIGNAL
internal/lua/       Sandboxed scripts, capabilities, hooks, storage, and command registry
internal/metrics/   Prometheus collectors and HTTP observations
internal/admin/     Private metrics/pprof Fiber listener and bearer auth
internal/backup/    Verified database/key/attachment archives and restore
internal/permissions/ v1 permission bits, effective resolver, hierarchy, overwrites
internal/protocol/  Wire-format helpers from the pinned snapshot
internal/store/     SQLite pool, migrations, queries
internal/nestkey/   Ed25519 key loading for nest identity and auth signing
internal/id/        Type-prefixed ULIDs
internal/logging/   slog setup
internal/version/   Spec, API, gateway, and build versions
migrations/         embedded forward-only SQL
spec/               vendored huginn-protocol snapshot
docs/               plan, progress, architecture, security, voice, video, auth, members, roles, attachments, deployment, ADRs
plans/              one chunk per session
```

Read `AGENTS.md` before changing code. The protocol repository is normative;
this repo must not invent wire fields, opcodes, or events.

## Security

- Treat every request body, header, filename, and WebSocket payload as
  untrusted.
- Enforce authentication and permissions server-side; UI gating is not
  security.
- Use parameterized SQL only. The database, nest key, and auth signing key live
  in a 0700 data directory as 0600 files.
- Never log tokens, private keys, signatures, challenges, message contents, or
  IP addresses without a retention policy.
- Terminate TLS at a reverse proxy in production.

See `docs/auth.md` for the identity flow, `docs/gateway.md` for the WebSocket
lifecycle, `docs/messages.md` for messaging, `docs/members.md` for invites and
members, `docs/roles.md` for roles and permissions, `docs/attachments.md` for
files and reactions, `docs/retention.md` for message eviction and disk
reclamation, `docs/voice.md` for voice sessions, ICE/TURN, and media ports,
`docs/video.md` for video codecs, simulcast, screen share, and layer selection,
`docs/lua.md` for the scripting sandbox and operator lifecycle,
`docs/operations.md` for metrics, admin, backup/restore, and integrity checks,
`docs/security.md` for the full model, `docs/deployment.md` for TLS and
operations, `docs/upgrade.md` for upgrades and rollback, and
`docs/compatibility.md` for version matrices.

## License

AGPL-3.0-or-later. See `LICENSE`.
