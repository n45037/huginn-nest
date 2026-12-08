# Huginn Nest

A self-hosted Huginn nest: a single-binary, Discord-like community server
written in Go with Fiber v3 and SQLite. The nest is authoritative for its own
identity, rooms, channels, messages, permissions, moderation, gateway events,
and (later) voice, video, and Lua scripting.

**Status:** N06 invites and members complete. The binary serves health,
readiness, nest info, the well-known document, the v1 auth flow, invite-only
registration, room/channel CRUD, member list/lookup/nickname, channel messages,
and the WebSocket gateway at `/gateway/v1` with heartbeats, resume, presence,
and message/member dispatches. SQLite, the nest identity and auth signing keys,
default community bootstrap, Docker packaging, and CI work. The vendored
protocol snapshot is pinned at `1.0.0-rc.1`. Roles and moderation land in N07.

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
| GET | `/api/v1/nest` | Public nest metadata, stats, features, and limits |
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
| GET/PATCH/DELETE | `/api/v1/channels/{channel_id}/messages/{message_id}` | Read, edit, or delete a message |
| GET | `/api/v1/nest/members` | List members ordered by join time |
| GET/PATCH | `/api/v1/nest/members/{user_id}` | Read a member or update a nickname |

Invite management is not in the pinned `1.0.0-rc.1` contract. Use the local
operator commands instead of inventing endpoints:

```bash
nest invite create [--expires 168h] [--max-uses 1]
nest invite list [--limit 50]
nest invite revoke <invite_id>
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
cmd/nest/           CLI: serve, invite, version
internal/config/    TOML + HUGINN_* config
internal/http/      Fiber routes, middleware, handlers
internal/auth/      Ed25519 challenge, registration, invite gate, tokens, bearer auth
internal/domain/    Fiber-free rooms, channels, messages, and members
internal/gateway/   WebSocket hub, sessions, heartbeat, resume, presence, member events
internal/invite/    Invite code generation and hashing
internal/permissions/ v1 permission bits and the owner/member stub
internal/protocol/  Wire-format helpers from the pinned snapshot
internal/store/     SQLite pool, migrations, queries
internal/nestkey/   Ed25519 key loading for nest identity and auth signing
internal/id/        Type-prefixed ULIDs
internal/logging/   slog setup
internal/version/   Spec, API, gateway, and build versions
migrations/         embedded forward-only SQL
spec/               vendored huginn-protocol snapshot
docs/               plan, progress, architecture, security, auth, members, deployment, ADRs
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
members, `docs/security.md` for the full model, and `docs/deployment.md` for
backups, upgrades, and TLS.

## License

AGPL-3.0-or-later. See `LICENSE`.
