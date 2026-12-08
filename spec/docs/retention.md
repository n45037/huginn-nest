# Message retention

Status: draft, v1. Defines the optional global message limit, its eviction
semantics, and the owner-only API. The wire schemas are
`../schemas/nest/retention-settings.yaml`,
`../schemas/nest/retention-status.yaml`, and
`../schemas/nest/retention-update-request.yaml`.

Retention is off by default. It is a soft limit intended for operators who want
predictable disk usage, not a security boundary.

## 1. Configuration

| Field | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Run the eviction worker |
| `max_messages` | `100000` | Target maximum across the whole nest |
| `batch_size` | `1000` | Messages deleted per eviction batch |
| `check_interval_ms` | `30000` | Minimum delay between worker passes |

The limit is global, not per channel. `batch_size` MUST NOT exceed
`max_messages`. A server MUST reject an invalid combination with
`400 invalid_request` and MUST NOT partially apply a `PATCH`.

## 2. Eviction order and soft limit

- Oldest messages are evicted first, ordered by `(created_at, id)`.
- The limit is soft: the count may briefly exceed `max_messages` by at most one
  batch while the worker catches up.
- When enabled, message insert and delete update the stored message count in the
  same transaction. After an insert that crosses the limit, the request path
  signals the worker without blocking the response.
- The worker deletes in batches with hysteresis: it keeps draining while the
  count is above the limit, then sleeps for `check_interval_ms`.
- On startup the worker reconciles the stored count with `COUNT(*)` and repairs
  drift.
- When disabled, the worker does nothing and no stored count is required for
  correctness.

## 3. What deletion removes

- Mentions, reactions, and attachments of an evicted message are deleted with
  it. Attachment files are handled by the deferred file-deletion queue.
- Replies keep the soft `reply_to` reference and render as "original message
  deleted"; an evicted parent does not cascade to replies.
- Read states keep `last_read_at` as a fallback, so evicting the cursor message
  does not mark the channel unread again.
- Search rows are removed by the implementation's delete triggers.
- Attachments are per-message in v1. If reuse is added later, deletion needs
  reference counting.
- Pinned messages are not exempt in v1. If pins are added later, they either
  count toward the limit or are explicitly exempt with documented behavior.
- Audit log entries and bans are never evicted by retention.

## 4. Disk reclamation

- Attachment files are not unlinked inline. Their storage keys enter a pending
  deletion queue with retries and backoff, so a failed unlink cannot block
  message eviction. Manual message deletes use the same queue.
- Implementations using SQLite SHOULD create the database with
  `auto_vacuum=INCREMENTAL`, run `PRAGMA incremental_vacuum` after eviction
  batches, and checkpoint the WAL at a safe interval.
- `VACUUM` is an explicit admin action, not part of the hot path.

## 5. API

`GET /api/v1/nest/retention` and `PATCH /api/v1/nest/retention` are owner-only.

- `GET` returns `RetentionStatus`: the settings, the current message count, the
  end of the last successful eviction, and the last reconciliation time.
- `PATCH` accepts a partial `RetentionUpdateRequest`, validates it, persists it
  without a restart, and returns the updated status. Enabling retention
  triggers reconciliation and an immediate drain.
- Non-owners receive `403 forbidden`.

## 6. Events and observability

Each eviction batch emits at most one `messages.pruned` dispatch per affected
channel, never one event per message. The payload is
`{channel_id, before_message_id, deleted_count}`; a null `before_message_id`
clears the channel cache, otherwise it is the oldest surviving message after
the batch. See [`events.md`](events.md) for the payload schema and client
rules. The uppercase `MESSAGES_PRUNED` label used in planning notes is
descriptive, not a wire event name.

Recommended metrics:

- `nest_messages_total`
- `nest_messages_evicted_total`
- `nest_retention_lag_seconds`
- `nest_retention_last_run_timestamp`

A server SHOULD warn in logs when the eviction rate cannot keep up with the
insert rate. A future `max_total_bytes` limit may reuse the same eviction path.
