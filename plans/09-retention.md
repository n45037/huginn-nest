# N09 — Message retention and disk management

Status: in progress
Goal: add the global, owner-controlled message retention cap, keep the stored
message count transactional, evict oldest messages asynchronously in batches,
emit one `messages.pruned` gateway event per channel per batch, queue evicted
attachment files through the existing deletion queue, and reclaim disk with
incremental auto-vacuum and WAL checkpoints.
Prerequisites: N08 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/retention.md`, `spec/docs/events.md` section 9,
`spec/schemas/nest/retention-settings.yaml`,
`spec/schemas/nest/retention-status.yaml`,
`spec/schemas/nest/retention-update-request.yaml`,
`spec/schemas/gateway/events/messages-pruned.yaml`, and the
Nest retention operations in `spec/openapi/nest.v1.yaml`.

## Protocol decisions and gaps recorded before coding

- The wire event is `messages.pruned`, not the planning label
  `MESSAGES_PRUNED`. It is emitted once per affected channel per batch through
  the channel audience.
- Retention settings live in `nest_settings` and change at runtime through the
  owner-only API. The TOML sketch in `docs/PLAN.md` is illustrative; the pinned
  contract, not config files, owns the wire shape.
- `nest_stats` already has `message_count`, `last_eviction_at`, and
  `last_reconcile_at` from `0001_init`. The API field is `last_evicted_at`;
  the mapping happens at the HTTP boundary.
- The spec requires transactional count maintenance when retention is enabled;
  the nest maintains it unconditionally with SQLite triggers so status reads
  are accurate before retention is ever enabled and cascading channel deletes
  cannot drift the count.
- The spec says read states keep `last_read_at` as a fallback. The nest has no
  read-state table yet (it is still a recorded gap), so there is nothing to
  preserve in N09.
- The spec mentions FTS5 delete triggers. Message search is not implemented
  yet, so there is no FTS table to clean; this remains a gap for the chunk that
  introduces search.
- `batch_size` must not exceed `max_messages`; invalid combinations are
  rejected with `400 invalid_request` and must not partially apply.
- Attachment rows cascade with their messages; storage keys are captured before
  deletion and queued in `pending_file_deletions`, never unlinked inline.
- Disk reclamation runs in the worker, never in the request path. `VACUUM`
  remains an explicit admin action and is out of scope.

## Tasks (4)

- [x] **Task 1 — Retention schema, count triggers, and store.**
  - Migration `0008_retention`: `nest_settings` key/value table seeded with the
    retention defaults, backfill `nest_stats.message_count` from `messages`,
    and triggers that maintain the count on message insert/delete (including
    cascading deletes).
  - Store: settings read/atomic partial update, status projection,
    reconciliation with `COUNT(*)`, oldest-first batch prune with per-channel
    boundary/count results, attachment-key queueing, `last_eviction_at`, and
    `incremental_vacuum` + WAL checkpoint.
  - Tests: defaults, update round-trip, trigger maintenance, reconcile drift,
    prune order/cascades/boundaries/queue, reclaim, concurrent insert/delete
    invariants.

- [x] **Task 2 — Retention settings and async worker.**
  - `internal/retention`: settings validation/merge, status/update service,
    defaults, and a worker with a non-blocking wake signal.
  - Startup reconciliation; immediate drain when enabled; oldest-first batches
    with hysteresis until `message_count <= max_messages`; disabled mode is a
    no-op.
  - Publish one `messages.pruned` per affected channel per batch with the oldest
    surviving message boundary (null when the channel is empty).
  - Log message count, evicted count, retention lag, and last-run time; warn
    when inserts outpace eviction.
  - Tests: validation, partial merge, disabled mode, drain/hysteresis, events,
    boundaries, reconcile-on-enable, reclaim invocation, wake signal, restart.

- [x] **Task 3 — HTTP API and runtime wiring.**
  - `GET /api/v1/nest/retention` and `PATCH /api/v1/nest/retention`, owner-only
    (`403 forbidden` for non-owners), with the pinned `RetentionStatus` shape.
  - Validate partial updates atomically (`minProperties: 1`, ranges,
    `batch_size <= max_messages`) without partial apply; return the updated
    status.
  - Enabling triggers reconciliation and an immediate drain; the create-message
    path sends a non-blocking drain signal after a successful insert.
  - Wire the worker into `serve` with explicit shutdown ordering and wire the
    API/notifier through HTTP options.
  - Tests: defaults, owner/non-owner, partial update, invalid combinations,
    status shape, enable signal, create-message signal, shutdown.

- [ ] **Task 4 — Docs, verification, and hand-off.**
  - Add `docs/retention.md`; update messages/gateway/architecture/security/
    deployment/README/PLAN/PROGRESS and the chunk index.
  - Run `make check`, `go test -race ./...`, `make spec-check`,
    `git diff --check`, Docker build/start, and a real-binary smoke test covering
    owner-only access, enabling retention, async eviction, `messages.pruned`,
    attachment file queueing, restart reconciliation, and disabled mode.
  - Stop at the N09 boundary.

## Acceptance criteria

- Retention is off by default and `GET` returns the default settings with an
  accurate message count.
- Only the owner can read or change retention; other members receive `403`.
- `PATCH` validates the merged settings and never partially applies an invalid
  combination.
- Enabling retention reconciles the count and drains over-limit messages
  without a restart.
- Message insert/delete keeps `nest_stats.message_count` in the same
  transaction, including cascading channel deletes.
- Eviction removes oldest `(created_at, id)` messages in batches, cascades
  mentions/reactions/attachments, and queues attachment storage keys.
- Each affected channel gets at most one `messages.pruned` per batch with a
  correct surviving boundary or `null`.
- The worker emits no events when retention is disabled.
- Disk reclamation runs in the worker through `incremental_vacuum` and a WAL
  checkpoint.
- Every new source file carries the AGPL header.
- `make check` and `go test -race ./...` are green.

## Verification

```bash
make check
go test -race ./...
make spec-check
git diff --check
docker build -t huginn-nest:dev .
```

## Stop rule

Do not start N10. Update `docs/PROGRESS.md` with a complete hand-off and stop.
