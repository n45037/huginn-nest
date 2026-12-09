# Compatibility

The pinned `huginn-protocol` snapshot is normative for wire behavior. This page
records what the nest implements and how versions relate.

## Current matrix

| Component | Version | Protocol snapshot | Notes |
|---|---|---|---|
| `huginn-nest` | 1.0.0 | 1.0.0-rc.2 | API v1, gateway v1, SQLite schema migrations `0001`–`0009` |
| `huginn-client` | client-owned | 1.0.0-rc.2 | Must negotiate API/gateway v1 and gate optional features on `features` |
| `huginn-flock` | flock-owned | 1.0.0-rc.2 | Listing verification only; never in the message or media path |
| `huginn-protocol` | 1.0.0-rc.2 | itself | Normative OpenAPI, AsyncAPI, schemas, and fixtures |

The nest vendors the snapshot in `spec/` and records its source in
`SPEC_SOURCE`. `make spec-check` verifies the vendored files against the
protocol checkout.

## Compatibility rules

- The public API is `/api/v1`; the gateway path is `/gateway/v1`. Both are
  additive-only within v1.
- Never remove or rename a v1 field, and never change a field type.
- Clients ignore unknown fields and unknown gateway events.
- Unknown feature flags are ignored; an absent or false flag means the feature
  is unavailable.
- Enums are open: unknown values become `unknown`, not errors.
- Pagination cursors and IDs are opaque.
- Timestamps are RFC 3339 UTC; errors use the stable error envelope.
- Deprecations get at least two minor releases and twelve months, plus a
  `Sunset` header and a discovery `deprecated` flag.
- Old clients keep working after a nest upgrade; the nest does not require a
  client update to serve v1.

## Nest feature flags

| Flag | Meaning |
|---|---|
| `media` | Voice/video signaling and the embedded SFU are enabled |
| `voice` | Voice sessions are enabled |
| `video` | VP8/VP9 camera and screen-share forwarding are enabled |
| `lua` | The sandboxed scripting runtime is enabled |
| `search` | Reserved; currently false |
| `flock_registration` | The nest can sign register/update/delete actions and advertise its public key |

`limits.message_length` is 4000 and `limits.attachment_mb` is 25 in 1.0.0.

## Database schema

- Migrations are forward-only and embedded in the binary.
- A 1.0.0 database has migrations `0001_init` through `0009_lua`.
- Newer binaries may apply additive migrations at startup. Downgrading the
  binary after a migration is not supported; restore a backup instead.
- `nest db status` reports applied and pending migrations.
- `nest db integrity` runs `PRAGMA integrity_check` and `PRAGMA foreign_key_check`.

## Docker and release artifacts

- Images are published to `ghcr.io/n45037/huginn-nest` for `linux/amd64` and
  `linux/arm64`, tagged with the release version and `latest`.
- GitHub releases contain `nest` binaries for linux/darwin/windows on
  amd64/arm64, `tar.gz` archives (zip on Windows), and `checksums.txt`.
- The binary reports its build version at `nest version` and in
  `nest_build_info{version,spec_version}`.

## Compatibility testing

- `make check` runs unit, store, HTTP, gateway, media, Lua, and CLI tests.
- `make spec-check` runs the protocol contract fixtures against the vendored
  snapshot.
- A release should also be exercised with the current client and flock builds
  against a disposable nest; those repositories own their own matrix rows.
