# N03 — Rooms and channels

Status: complete
Goal: add the nest owner flag and a permission stub, then implement room and
channel persistence, CRUD, ordering, pagination, default bootstrap, and HTTP
contract tests.
Prerequisites: N02 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/permissions.md`, the Rooms/Channels operations in
`spec/openapi/nest.v1.yaml`, and the room/channel schemas.

## Scope notes

- Permissions land fully in N07. N03 adds a stub resolver: the nest owner gets
  every v1 permission; other authenticated members get `VIEW_CHANNEL` only
  until the default `@everyone` role exists. This keeps rooms/channels usable
  without inventing role storage early.
- The first registered user becomes the nest owner. The owner flag is stored on
  `users`; N06/N07 expose it through member responses.
- Hidden channels and channel overwrites are N07. N03 channels are visible to
  every authenticated member.
- Gateway events for room/channel changes are N04. Handlers publish nothing yet.
- Messages, attachments, and voice sessions do not exist yet, so channel delete
  only removes the channel row.

## Tasks (5 max)

- [x] **Task 1 — Owner flag, permission stub, and community schema.**
  - Migration `0003_rooms_channels.sql`: add `users.is_owner` with a single-owner partial unique index and promote the earliest existing user; create `rooms` and `channels` with constraints, foreign keys, and ordering indexes.
  - Set `is_owner = 1` for the first account created in `RegisterUser`; return it through `store.User` and auth principals.
  - Add `internal/permissions` with the v1 bit constants, `Set`, owner resolution, and the temporary member stub.
  - Tests: owner assignment, migration idempotence, permission resolution.

- [x] **Task 2 — Room store and domain CRUD.**
  - Store methods: paged list ordered by `(position, id)`, get, create, update, delete, next position, and delete protection when channels exist.
  - Domain methods with validation: 1–100 character names, positions 0–1000, append-by-default positions, unknown IDs as `not_found`, non-empty rooms as `conflict`.
  - Tests: create/update/delete, ordering, pagination boundaries, conflict, not found, validation.

- [x] **Task 3 — Channel store and domain CRUD.**
  - Store methods: paged list ordered by `(room.position, channel.position, id)` with optional room filter, get, create, update, delete, next position.
  - Domain validation: room must exist, type must be `text`, `voice`, or `video`, name/topic/position/nsfw/slowmode limits, explicit `null` topic clears it, room/type are immutable.
  - Tests: all three types, unknown type, missing room, topic set/clear, slowmode bounds, ordering, filter, not found.

- [x] **Task 4 — Default community bootstrap.**
  - Create once on first start (recorded in `nest_meta`) inside a transaction: a `Welcome` room, a `general` text channel, and a `General` voice channel. Re-running must not duplicate them after restarts or empty CRUD operations.
  - Wire the domain service and bootstrap into `cmd/nest`.
  - Tests: first-run defaults, idempotence, no recreation after all rooms are deleted.

- [x] **Task 5 — HTTP endpoints, integration tests, docs, and hand-off.**
  - Add bearer-protected room/channel routes with `MANAGE_CHANNELS` checks, `VIEW_CHANNEL` on get, `404` for unknown IDs, and the shared error envelope.
  - Implement `limit` (1–100, default 50) and opaque scope-bound cursors with `next`/`prev`/`has_more`; invalid cursors return `400 invalid_cursor`.
  - Add channel `room_id` filtering and crypto-shaped ID validation.
  - HTTP tests: owner creates/updates/deletes, member is read-only, unauthenticated is `401`, hidden/unknown is `404`, pagination round trip, invalid cursor, pagination with a room filter, channel topic null.
  - Update `docs/architecture.md`, `docs/auth.md` owner note, `README.md`, `docs/PLAN.md`, and the complete `docs/PROGRESS.md` hand-off.

## Acceptance criteria

- Room and channel JSON matches the pinned schemas exactly, including millisecond timestamps and null fields.
- Rooms are ordered by ascending position; channels by room position then channel position.
- The owner can manage rooms/channels; a non-owner member cannot and receives `403 forbidden`.
- Every authenticated member can list and read channels under the N03 permission stub.
- Deleting a room that still has channels returns `409 conflict`; deleting an empty room returns `204`.
- Default community creation is idempotent and survives restarts.
- Pagination is stable and cursor-scoped; a cursor from one endpoint/filter is rejected by another.
- Every new source file carries the AGPL header.
- `make check` and `go test -race ./...` are green.

## Verification

```bash
make check
go test -race ./...
make spec-check
git diff --check
```

Results on 2026-12-08:

- `make check`: green.
- `go test -race ./...`: green.
- `make spec-check`: contract check passed, manifest verified.
- Docker image built and started healthy.
- Real-binary smoke test: default `Welcome` room with `general`/`General`, owner CRUD, member `403`, and room pagination.

## Stop rule

Do not start N04. Update `docs/PROGRESS.md` with a complete hand-off and stop.
