# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and this project uses
[semantic versioning](https://semver.org/spec/v2.0.0.html). The wire contract is
versioned separately by `huginn-protocol`; see `SPEC_VERSION` and
`docs/compatibility.md`.

## [Unreleased]

### Added

- Signed flock registration: `internal/flock` well-known discovery, canonical
  Ed25519 challenge actions, register/update/delete/status, `nest flock`
  commands, and the private `/flock` admin page. `features.flock_registration`
  is now true.
- Owner-editable nest metadata through `PATCH /api/v1/nest`; owner-edited
  values persist across restarts.
- `PATCH /api/v1/users/@me` and `GET /api/v1/users/{user_id}` profile operations.
- `POST /api/v1/channels/{channel_id}/typing` with a per-member/per-channel
  rate limit and `typing.start` publication.
- Room and channel gateway events for create, update, and delete; channel
  events remain audience-filtered.
- Protocol snapshot and wire version pinned to `1.0.0-rc.2`.

## [1.0.0] - 2026-12-09

First public release, implementing the `huginn-protocol` `1.0.0-rc.1` snapshot.

### Added

- Single-binary nest: Fiber v3 HTTP/WebSocket listener, embedded SQLite
  migrations, graceful shutdown, and a non-root Docker image.
- Nest identity (Ed25519), discovery documents, health/readiness, and feature
  flags.
- Ed25519 challenge/registration/verify, EdDSA access tokens, hashed rotating
  refresh tokens, logout, rate limits, and auth audit rows.
- Rooms, text/voice/video channels, default bootstrap, cursor pagination, and
  server-side permissions with role hierarchy and channel overwrites.
- WebSocket gateway with HELLO/IDENTIFY/READY, heartbeats, sequenced dispatch,
  bounded resume replay, presence, backpressure, and live revocation.
- Text messages with nonce idempotency, slowmode, embeds, mentions, edits,
  deletes, before/after/around pagination, and gateway events.
- Invite-only registration, invite lifecycle commands, member list/get/nickname
  API, and member events.
- Roles, channel overwrites, permission resolver, role CRUD, and gateway
  audience filtering.
- Authenticated attachment upload/download with validation, reactions, and an
  asynchronous file-deletion/prune worker.
- Owner-controlled global message retention with asynchronous oldest-first
  eviction, per-channel `messages.pruned` events, attachment queueing, and
  incremental-vacuum/WAL reclamation.
- Embedded Pion v4 SFU for Opus voice, VP8/VP9 video, camera and screen-share
  sources, simulcast layer selection from REMB, keyframe translation, and live
  `STREAM` enforcement.
- Opt-in, capability-scoped Lua scripting in disposable sandbox processes with
  message/member/voice/command hooks, persistent storage, logs, operator
  lifecycle, and live reload.
- Private admin listener with Prometheus metrics and optional pprof; public
  security headers and a JSON body limit.
- Verified backup/restore archives (database snapshot, private keys, and
  attachments), migration status, and SQLite integrity checks.
- GoReleaser configuration and a tag-triggered release workflow with checksums
  and multi-architecture Docker images.

### Security

- All request bodies, headers, filenames, and WebSocket payloads are treated as
  untrusted; SQL is parameterized; permissions are enforced server-side.
- Nest/auth private keys and the database live in a 0700 data directory as 0600
  files; backups containing them are documented as secrets.
- Auth, message, upload, invite, and gateway connection rates are limited.
- Lua scripts run with no ambient filesystem, network, database, or key access;
  every side effect is capability-checked again in the parent process.

[Unreleased]: https://github.com/n45037/huginn-nest/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/n45037/huginn-nest/releases/tag/v1.0.0
