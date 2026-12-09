# Changelog

All notable changes to the Huginn protocol are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Spec versions use `MAJOR.MINOR.PATCH`; release tags use `spec-vMAJOR.MINOR.PATCH`.
A published tag is immutable.

## [Unreleased]

## [1.0.0-rc.2] - 2026-12-09

### Added

- `POST /api/v1/channels/{channel_id}/typing`, the missing REST trigger for the
  already-published `typing.start` dispatch. The request has no body, requires
  `VIEW_CHANNEL` and `SEND_MESSAGES`, returns `204`, is rate limited per member
  and channel, persists nothing, and emits `typing.start` to channel viewers.
- Typing indicator semantics in `docs/messages.md` and the trigger reference in
  `docs/events.md`.

### Compatibility

- RC.2 is additive to RC.1. No existing field, endpoint, event, error code, or
  permission bit changes. Unknown clients ignore the new endpoint; updated
  clients send it only when the dispatch and feature surface are present.

## [1.0.0-rc.1] - 2026-12-08

### Added

- `docs/errors.md` consolidating the REST error envelope and catalog, gateway
  close codes, `VOICE_SIGNAL` error codes, rate-limit behavior, request IDs, and
  `details` shapes. `docs/conventions.md`, `docs/gateway.md`, and
  `docs/media.md` now link to it instead of duplicating the tables.
- Nine ADRs under `docs/adr/` with an index: wire model, schema toolchain,
  identifiers, identity and token rotation, pagination, gateway sessions,
  errors and request IDs, compatibility, and media signaling.
- The accepted v1 decisions for nest key rotation, flock health checks and
  report retention, presence aggregation, voice and video scope, mentions,
  attachment URLs, reaction encoding, registration, and flock federation/audit
  scope.
- `docs/adoption.md` with the downstream snapshot, manifest, contract-check, and
  stable-release gate.
- `docs/versioning.md` release-candidate rules and the immutable
  `spec-v1.0.0-rc.1` candidate tag.
- Explicit registration contract: `POST /api/v1/auth/register`, the
  registration request schema, and the `registration_closed`, `invalid_invite`,
  `not_registered`, `already_registered`, and `username_taken` error codes.
- User profile and self-update schemas plus `GET/PATCH /api/v1/users/@me` and
  `GET /api/v1/users/{user_id}`.
- Permission bitfield schema and `docs/permissions.md`; role and member schemas
  with list, create, update, and delete endpoints for roles.
- Owner-only nest metadata update and retention status/update endpoints, with
  `docs/retention.md`.
- Room and channel schemas and CRUD endpoints, including filtered channel
  listing and room deletion conflict rules.
- Message, message-create, message-update, embed, attachment, reaction, and
  message-list schemas; channel message CRUD with `before`/`after`/`around`
  cursors; reaction add/remove; authenticated attachment upload and download.
- `docs/messages.md` defining idempotent sends, pagination, edits, deletes,
  mentions, embed validation, attachments, and reactions.
- Optional `limits` on the discovery document and nest info.
- Golden and negative fixtures for every new schema, including registration,
  role, member, room, channel, message, embed, attachment, reaction, and
  retention shapes.
- `docs/events.md` and 22 concrete gateway dispatch schemas for
  `message.create`, `message.update`, `message.delete`, `reaction.add`,
  `reaction.remove`, `typing.start`, `messages.pruned`, `room.*`, `channel.*`,
  `member.*`, `role.*`, `presence.update`, `voice.state`, and
  `voice.speaking`, each with a complete-dispatch golden fixture and at least
  one negative fixture.
- `READY.d.session_id`, an opaque diagnostic session identifier.
- AsyncAPI event messages and `sendDispatch` operation entries for every known
  dispatch type, plus the event catalog and schema map.
- Gateway documentation for event sequencing, authorization, fan-out,
  self-events, ephemeral events, retention pruning, presence, and voice-state
  scope.
- `docs/media.md` defining voice session lifecycle, `VOICE_SIGNAL` signaling,
  SDP/ICE/DTLS profile, codec policy, moderation, security, and failure
  handling.
- Voice REST contract: `GET/POST/PATCH/DELETE
  /api/v1/channels/{channel_id}/voice` and `PATCH
  /api/v1/channels/{channel_id}/voice/{user_id}`, with `voice-session`,
  `voice-roster`, `voice-state`, `voice-join-request`, `voice-update-request`,
  `voice-moderation-request`, `ice-server`, and `voice-media-policy` schemas.
- `VOICE_SIGNAL` gateway message and payload schema for offers, answers,
  trickle ICE, and server errors, exposed through AsyncAPI send and receive
  operations.
- `MUTE_MEMBERS` (bit 12) and `DEAFEN_MEMBERS` (bit 13) permission bits, and
  the `voice_unavailable` error code.
- Optional additive `voice.state` fields `voice_session_id`, `self_video`, and
  `self_stream`; the payload is the shared REST `VoiceState` object.
- Golden and negative fixtures for every voice schema and `VOICE_SIGNAL`
  variant.
- `docs/flock.md` defining the flock trust model, registration and signature
  flow, well-known verification and SSRF constraints, listing status, search,
  reports, admin moderation, and replaceability.
- The flock well-known document at `/.well-known/huginn-flock.json`, the shared
  `SoftwareInfo` schema, and flock API version advertisement.
- `openapi/flock.v1.yaml` with 12 operations: flock discovery, challenge
  issuance, signed register/update/delete, search and detail, public reports,
  and admin listing/report moderation.
- Flock schemas for the well-known document, challenge request and response,
  signed action, listing, listing list, report create/list/update, and admin
  listing update.
- Optional additive nest well-known fields `public_key`, `tags`, and `software`;
  `public_key` is required when `features.flock_registration` is true.
- The `verification_failed` error code and the `rpt_` report ID prefix.
- Golden and negative fixtures for every flock schema and the nest well-known
  key requirement.
- `docs/versioning.md` defining spec SemVer, draft and released versions, tag
  immutability, the changelog rule, deprecation windows, and the release
  checklist; `scripts/release-check.mjs` and `make release-check` gate the
  release.
- `scripts/codegen.mjs` generating structural Go and Rust types from every
  schema into gitignored `dist/codegen/`, plus `docs/codegen.md`, `make codegen`,
  and `make codegen-check`. The check compiles both outputs and deserializes all
  99 golden fixtures into the generated Rust types.
- `scripts/snapshot.mjs` building a deterministic `dist/spec-snapshot/` with a
  SHA-256 `manifest.json`, and `scripts/contract-check.mjs` verifying a
  repository, snapshot, or downstream `spec/` tree. Adds `make snapshot`,
  `make snapshot-check`, `make contract-check`, and `docs/contracts.md`.
- CI jobs for the snapshot contract check and for Go/Rust codegen compilation.

### Changed

- `POST /api/v1/auth/verify` now authenticates an existing account only.
  Unknown public keys return `404 not_registered`; clients create the account
  once with `/api/v1/auth/register`. This is a draft-only refinement made before
  the first non-draft release; no released field, endpoint, or error code was
  removed or renamed.

### Compatibility

- P02 is additive to the v1 REST surface and is included in
  `1.0.0-rc.1`.
- P03 is additive to the v1 gateway surface. It does not add the
  `RESUME`, `RESUMED`, `HEARTBEAT_ACK`, or `INVALID_SESSION` opcodes; the P01
  lifecycle remains canonical. Unknown event types remain ignorable.
- The retention-prune wire event is `messages.pruned`. Uppercase planning labels
  such as `MESSAGES_PRUNED` are not wire values.
- P04 is additive to the v1 REST and gateway surface. `voice.state` keeps its
  P03 required fields and only adds optional fields. `VOICE_SIGNAL` is a new
  gateway op, but it is feature-gated: a client sends it only after a voice
  join and only when the nest advertises media.
- P04 does not define a `VOICE_STATE` gateway op. Joining, updating, and
  leaving voice are REST operations; roster changes are `voice.state`
  dispatches. The master-plan `VOICE_STATE` sketch is descriptive only.
- P05 is additive to the v1 REST surface. It adds a separate flock OpenAPI
  document and does not change any nest endpoint or field that P01–P04
  published. The nest well-known document only gains optional fields;
  `public_key` becomes required only for nests that advertise
  `features.flock_registration`.
- P05 normalizes the master-plan flock sketch to `/api/v1` and
  `/.well-known/huginn-flock.json`. The master-plan `/v1/challenges` and
  `/.well-known/huginn-nest.json` paths are descriptive only; the normative nest
  well-known path remains `/.well-known/huginn`.
- P05 listing metadata is derived from the nest well-known document. The signed
  registration action authorizes an action and URL; it does not carry editable
  listing fields. Flock listings remain discovery hints, and direct nest
  connections and invite links work without a flock.
- P05 adds the `verification_failed` error code and the `rpt_` report ID prefix.
  Older clients ignore the new code and prefix.
- P06 is tooling-only. It adds no wire field, endpoint, opcode, event, error
  code, or permission bit. Version sources and generated output do not change
  the protocol surface.
- Specification snapshots are the vendoring unit. A downstream repository that
  edits its vendored `spec/` tree has forked the contract; `contract-check`
  fails on hash mismatches and unlisted contract files.
- Generated Go and Rust types are structural aids and are not committed here.
  The JSON Schemas remain normative, and a codegen limitation is not a license
  to weaken a schema.
- P07 is documentation and decision work. It adds no wire schema change; it
  consolidates errors, records the ADRs and v1 defaults, adds the adoption
  guide, and updates the flock well-known example to the documented 300-second
  health-check interval.
- `1.0.0-rc.1` is the first vendorable tag. It includes P02–P07. The stable
  `1.0.0` tag is gated on all three implementations vendoring the RC snapshot
  and passing the contract check.
- The `spec-v1.0.0-draft` tag remains an immutable P01 snapshot. It does not
  include P02–P07. Do not move it, delete it, or reuse the identifier.

## [1.0.0-draft] - 2026-12-08

### Added

- Repository skeleton: README, changelog, `SPEC_VERSION`, and validation
  tooling layout.
- `docs/conventions.md` defining IDs, timestamps, pagination, errors,
  authentication, idempotency, unknown-field handling, version negotiation,
  rate limits, and security requirements.
- Nest OpenAPI 3.1 skeleton covering the well-known document, Ed25519
  challenge/verify, token refresh, logout, and nest info.
- Common schemas for errors, timestamps, and feature flags; nest schemas for
  summaries, auth requests and responses, token pairs, users, and nest info.
- Golden and invalid fixtures for every schema added so far.
- `docs/compatibility.md` to track spec and implementation versions.
- Gateway AsyncAPI 3.1 document with HELLO, IDENTIFY, READY, HEARTBEAT, and
  DISPATCH, plus `docs/gateway.md` lifecycle, heartbeat, resume, and close-code
  rules.
- Gateway schemas and golden/invalid fixtures.
- Pinned validation toolchain: Ajv 2020-12 fixture runner, AsyncAPI parser,
  Redocly OpenAPI lint, repository linting, `make check`, and GitHub Actions.
