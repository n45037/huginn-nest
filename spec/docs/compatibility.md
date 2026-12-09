# Compatibility

Status: release candidate. This document tracks which spec versions exist and
which implementations vendor them. It is updated with every release.

## Spec versions

| Spec version | Status | Tag | Notes |
|---|---|---|---|
| `1.0.0-rc.2` | release candidate | `spec-v1.0.0-rc.2` | Adds the `POST /api/v1/channels/{channel_id}/typing` trigger to `typing.start`; otherwise identical to RC.1 |
| `1.0.0-rc.1` | release candidate, superseded | `spec-v1.0.0-rc.1` | P02–P06 wire surface plus the P07 error catalog, ADRs, decisions, and adoption guide |
| `1.0.0-draft` | draft | `spec-v1.0.0-draft` | P01 foundation snapshot only |

A draft or release candidate may change between commits. Once a tag is
published, the tag is immutable and v1 is additive-only.

### Release candidate notes

- `1.0.0-rc.1` is the first tag that includes the registration split, users,
  roles, members, rooms, channels, messages, attachments, retention, gateway
  events, voice signaling, and the flock directory.
- `1.0.0-rc.2` is additive. It defines the missing client trigger for the
  already-published `typing.start` dispatch. The endpoint requires
  `VIEW_CHANNEL` and `SEND_MESSAGES`, returns `204`, is rate limited, and
  persists nothing. No existing field, endpoint, event, error code, or
  permission bit changes.
- P07 adds no wire schema change. It consolidates the error catalog, records the
  nine ADRs, documents the accepted v1 defaults, and adds the downstream
  adoption guide.
- The flock well-known example now advertises `health_check_interval_ms:
  300000`. The schema range is unchanged; the example matches the documented
  v1 default.
- The stable `1.0.0` tag is gated on all three implementations vendoring the
  RC.2 snapshot and passing the contract check. See [Adoption](adoption.md).

### Draft revision notes

- The `spec-v1.0.0-draft` tag points at the P01 snapshot. It does **not**
  include P02, P03, P04, or P05. Do not vendor the tag and expect registration,
  users, roles, members, rooms, channels, messages, attachments, retention,
  gateway events, voice signaling, or the flock directory.
- The P02, P03, P04, and P05 working tree is untagged. Downstream repositories
  that vendor it should pin the commit, not the P01 tag, until a new draft tag is
  published.
- P02 adds an explicit registration step. `POST /api/v1/auth/verify` now
  authenticates existing accounts only; an unknown public key returns
  `404 not_registered`. Clients must call `POST /api/v1/auth/register` once.
  This refinement happens before the first non-draft release and does not
  remove or rename a released field.
- P02 adds optional `limits` to discovery and nest info. Older clients ignore
  them; new clients fall back to the schema defaults when they are absent.
- P03 adds 22 concrete gateway event schemas and the `docs/events.md` catalog:
  `message.*`, `reaction.*`, `typing.start`, `messages.pruned`, `room.*`,
  `channel.*`, `member.*`, `role.*`, `presence.update`, `voice.state`, and
  `voice.speaking`. All are additive to the P01 dispatch envelope; clients that
  do not know an event ignore it and advance their sequence.
- P03 adds `READY.d.session_id`, an opaque diagnostic identifier. It is not a
  credential and is not used for resume; older clients ignore it.
- P03 does not add `RESUME`, `RESUMED`, `HEARTBEAT_ACK`, or `INVALID_SESSION`
  opcodes. The P01 flow remains canonical: resume travels in
  `IDENTIFY.d.resume_token`, acceptance is `READY.d.resumed`, heartbeat
  acknowledgement is a client `HEARTBEAT`, and failures use close codes.
- The wire event name for retention pruning is `messages.pruned`. Uppercase
  planning labels such as `MESSAGES_PRUNED` are descriptive only and MUST NOT be
  sent as `d.event` values.
- P04 adds the voice session REST contract and the `VOICE_SIGNAL` gateway
  operation. Both are additive and feature-gated by `media` and `voice`;
  `video` gates video and screen tracks. Older clients ignore the new endpoints
  and never send `VOICE_SIGNAL`.
- P04 adds optional fields to `voice.state`: `voice_session_id`, `self_video`,
  and `self_stream`. The P03 required fields are unchanged, and the payload is
  now the shared REST `VoiceState` object.
- P04 adds permission bits 12 (`MUTE_MEMBERS`) and 13 (`DEAFEN_MEMBERS`) and
  the `voice_unavailable` error code. Older clients that do not know the bits
  preserve them and ignore them.
- P04 does not add a `VOICE_STATE` gateway op. Voice state changes are REST and
  fan out as `voice.state`; SDP and ICE travel in `VOICE_SIGNAL`.
- P05 adds a separate flock OpenAPI 3.1 document and the
  `/.well-known/huginn-flock.json` discovery document. Flock REST paths are
  under `/api/v1`; the master-plan `/v1` sketch is not normative.
- P05 adds signed flock registration, update, and delete. The signed action is
  Ed25519 over `huginn-flock-v1`, the action, nest ID, canonical URL, challenge,
  and timestamp. Listing metadata is derived from the nest well-known document,
  so a signed action does not carry editable listing fields.
- P05 adds optional nest well-known fields `public_key`, `tags`, and `software`.
  `public_key` is required only when `features.flock_registration` is true.
  Older clients ignore the new fields.
- P05 adds the `verification_failed` error code (`422`) and the `rpt_` report ID
  prefix. Older clients ignore unknown codes and IDs.
- Flock listings are discovery hints. A client MUST verify the nest directly
  over TLS and MUST NOT treat flock metadata as an identity assertion.
- P06 adds tooling only: `docs/versioning.md`, `docs/codegen.md`,
  `docs/contracts.md`, the codegen script, snapshot builder, contract runner,
  and CI jobs. It does not change any wire field, endpoint, opcode, event,
  error code, or permission bit.

## Implementation matrix

| Implementation | Repository | Vendored spec | Contract check | Generated types | REST v1 | Gateway v1 | Flock API v1 | Status |
|---|---|---|---|---|---|---|---|---|
| Huginn Nest | `huginn-nest` | none | none | not adopted | no | no | n/a | not started |
| Huginn Client | `huginn-client` | none | none | not adopted | no | no | n/a | not started |
| Huginn Flock | `huginn-flock` | none | none | not applicable | n/a | n/a | no | not started |

`none` means the repository has not vendored a snapshot yet. Downstream
repositories record the exact value of `SPEC_VERSION` in their vendored `spec/`
directory. `Contract check` becomes `passing` only when the downstream CI runs
the check from [Contracts](contracts.md) against its vendored snapshot.

The generated Go and Rust types from [Codegen](codegen.md) are optional
structural aids. An implementation may consume them, generate its own types, or
use hand-written types; the schemas remain normative.

## Contract snapshots

A snapshot is the unit of vendoring. `make snapshot` writes
`dist/spec-snapshot/` with a `manifest.json` of SHA-256 hashes. Downstream CI
runs:

```bash
node scripts/contract-check.mjs --spec spec
```

The check verifies the manifest hashes, all five version sources, schema
coverage, and every golden and invalid fixture. A modified vendored snapshot
fails. See [Contracts](contracts.md) for the complete flow.

RC.2 snapshot status:

| Consumer | Snapshot | `SPEC_VERSION` recorded | Hash recorded | Contract check |
|---|---|---|---|---|
| `huginn-nest` | RC.2 pending | no | no | not running |
| `huginn-client` | RC.2 pending | no | no | not running |
| `huginn-flock` | RC.2 pending | no | no | not running |

The protocol repository publishes `1.0.0-rc.2` but does not record it as
adopted on behalf of any downstream repository. Adoption is recorded only after
that repository's CI passes the contract check.

`1.0.0-rc.2` is the current vendorable release tag. Downstream repositories
vendor its complete snapshot, record the manifest hash and source commit, and
run the contract check in CI. `1.0.0` is cut only after the adoption gate in
[Adoption](adoption.md) is satisfied.

## Compatibility rules

- v1 is additive-only. Fields, endpoints, opcodes, events, and error codes are
  never removed or renamed within v1.
- Unknown fields, response headers, error codes, and gateway events are
  ignored by clients.
- A breaking change requires a new major version and a migration guide.
- Deprecations receive at least two minor releases and twelve months of notice.
- Published tags are immutable. A correction ships as a new patch version.
- Adding a required request field, removing a field, changing a field type, or
  changing the meaning of an existing value is breaking.
- Tooling changes, fixture documentation, and generated-type layout are not
  wire changes, but a fixture change still requires a schema review.

## Verification

Downstream repositories vendor this repository's snapshot under `spec/` and run
`node scripts/contract-check.mjs --spec spec` in their own CI. The mapping from
fixture to schema is recorded in `fixtures/manifest.yaml`; `make check` and
`make snapshot-check` in this repository run the same checks. A downstream
`passing` entry in the implementation matrix means the contract check runs on
every change, not that the implementation is feature-complete.
