# Message retention — Huginn Nest

Status: N09 complete. Normative sources:
`spec/docs/retention.md`, `spec/schemas/nest/retention-settings.yaml`,
`spec/schemas/nest/retention-status.yaml`,
`spec/schemas/nest/retention-update-request.yaml`, and
`spec/schemas/gateway/events/messages-pruned.yaml`.

Retention is an optional, global, owner-controlled cap on the total number of
messages in the nest. It is off by default. The cap is a soft operational limit
for predictable disk use, not a security boundary.

## Configuration

Stored in `nest_settings` and changed at runtime; no restart is required.

| Field | Default | Bounds | Meaning |
|---|---|---|---|
| `enabled` | `false` | boolean | Run the eviction worker |
| `max_messages` | `100000` | 100–1,000,000,000 | Target maximum across all channels |
| `batch_size` | `1000` | 1–10,000 | Messages deleted per batch |
| `check_interval_ms` | `30000` | 1,000–3,600,000 | Minimum delay between worker passes |

`batch_size` must not exceed `max_messages`. The API validates the merged
result, so a partial update can fail because of a value already stored.

## API

`GET /api/v1/nest/retention` and `PATCH /api/v1/nest/retention` are owner-only.
Other authenticated members receive `403 forbidden`; unauthenticated requests
receive `401 unauthorized`.

`GET` returns `RetentionStatus`:

```json
{
  "settings": {
    "enabled": true,
    "max_messages": 100000,
    "batch_size": 1000,
    "check_interval_ms": 30000
  },
  "message_count": 42,
  "last_evicted_at": "2026-12-09T08:37:55.956Z",
  "last_reconciled_at": "2026-12-09T08:38:00.000Z"
}
```

`PATCH` accepts any non-empty subset of the settings, validates the merged
configuration atomically, persists all four fields in one transaction, and
returns the updated status. Invalid bodies return `400 invalid_request` with
`details.field`; no field is partially applied.

```bash
curl -X PATCH \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled":true,"max_messages":50000,"batch_size":500}' \
  https://nest.example.com/api/v1/nest/retention
```

Enabling retention requests a count reconciliation followed by an immediate
drain. The request path only sends a non-blocking wake signal; it never deletes
messages inline.

## Count maintenance

Migration `0008_retention` seeds the settings and adds SQLite triggers that keep
`nest_stats.message_count` equal to `COUNT(*)` after message inserts and deletes.
The count is maintained even while retention is disabled, so status reads are
accurate before the first enable and cascading channel deletes cannot drift it.
Startup reconciliation repairs any drift and records `last_reconcile_at`.

## Eviction

- Oldest messages first, ordered by `(created_at, id)`.
- The worker drains while `message_count > max_messages`, deleting at most
  `min(batch_size, message_count - max_messages)` messages per transaction, then
  sleeps for `check_interval_ms`. The final batch is clamped to the excess, so a
  single over-limit message never triggers a full batch.
- The limit is soft: a burst may briefly exceed it by up to one batch.
- A successful message insert signals the worker without blocking the response.
  When disabled, the signal is dropped.
- Disabling retention stops further draining; an in-flight loop observes the
  disabled setting and exits.
- Deleting a message cascades to mentions, reactions, and attachments. Replies
  keep the soft `reply_to` reference. Pinned messages are not exempt because pins
  are not implemented.
- Attachment storage keys are captured before deletion and inserted into
  `pending_file_deletions` in the same transaction. Files are never unlinked in
  the eviction path.
- After a pass that deleted something, the worker runs
  `PRAGMA incremental_vacuum` and `PRAGMA wal_checkpoint(TRUNCATE)`. `VACUUM`
  remains an explicit admin action.

## Events

Each eviction batch emits at most one channel-scoped `messages.pruned` dispatch
per affected channel:

```json
{
  "op": "DISPATCH",
  "seq": 17,
  "d": {
    "event": "messages.pruned",
    "data": {
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "before_message_id": "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "deleted_count": 12
    }
  }
}
```

`before_message_id` is the oldest surviving message in that channel after the
batch, or `null` when the channel became empty. Clients delete cached messages
older than the boundary; a null boundary clears the channel cache. No event is
emitted when retention is disabled or when a batch deletes nothing.

The planning label `MESSAGES_PRUNED` is descriptive only; the wire event is
`messages.pruned`.

## Observability

The worker logs the deleted count, resulting message count, configured limit,
retention lag (age of the oldest message at pass start), and the pass timestamp.
It warns when the count is still above the limit after a drain, meaning inserts
are outpacing eviction. The spec's suggested metric names are
`nest_messages_total`, `nest_messages_evicted_total`,
`nest_retention_lag_seconds`, and `nest_retention_last_run_timestamp`; a metrics
surface is not implemented yet.

## Interaction with other features

- **Attachments:** eviction only queues keys. The attachment cleanup worker
  performs retries with exponential backoff and removes the files.
- **Read states:** not implemented yet. When they land, `last_read_at` is the
  fallback for an evicted cursor message.
- **Search:** not implemented yet. A future FTS5 table must clean its rows from
  message-delete triggers.
- **Audit log and bans:** never evicted by retention.

## Limitations and follow-ups

- `nest_stats.last_reconcile_at` is returned as `last_reconciled_at` at the HTTP
  boundary; the database column name is unchanged.
- There is no per-channel quota, byte-based limit, pin exemption, or dry-run
  preview in v1.
- Concurrent owner `PATCH` requests are serialized only by SQLite write locking;
  there is no optimistic-concurrency token.
- Metrics, configurable cleanup intervals, and an admin-triggered `VACUUM`
  belong to N13.
- Disk reclamation is incremental; SQLite may keep free pages. Monitor free
  disk and schedule backups independently of retention.
