# Messages — Huginn Nest

Status: N05 messaging plus N08 attachments/reactions and N09 retention, pinned to
`huginn-protocol` `1.0.0-rc.1`.
Normative sources: `spec/docs/messages.md`, the message operations in
`spec/openapi/nest.v1.yaml`, `spec/schemas/nest/message*.yaml`, and
`spec/docs/events.md`.

## Endpoints

| Method | Path | Permission | Result |
|---|---|---|---|
| GET | `/api/v1/channels/{channel_id}/messages` | `VIEW_CHANNEL` | Paged messages, oldest first |
| POST | `/api/v1/channels/{channel_id}/messages` | `VIEW_CHANNEL` + `SEND_MESSAGES` | `201` new, `200` nonce replay |
| GET | `/api/v1/channels/{channel_id}/messages/{message_id}` | `VIEW_CHANNEL` | One message |
| PATCH | `/api/v1/channels/{channel_id}/messages/{message_id}` | author or `MANAGE_MESSAGES` | Edited message |
| DELETE | `/api/v1/channels/{channel_id}/messages/{message_id}` | author or `MANAGE_MESSAGES` | `204`, idempotent |
| POST | `/api/v1/channels/{channel_id}/attachments` | `VIEW_CHANNEL` + `SEND_MESSAGES` | `201` Attachment |
| GET | `/api/v1/attachments/{attachment_id}` | bearer + channel visibility | File bytes |
| PUT/DELETE | `/api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me` | `VIEW_CHANNEL` + `SEND_MESSAGES` | `204`, idempotent |

Unknown channels, invalid channel IDs, hidden channels, and messages from another
channel look absent (`404`). Malformed path IDs return `400 invalid_request`.
JSON bodies require `Content-Type: application/json`.

## Message shape

The response matches the pinned `Message` schema:

- `id` is a server-generated `msg_` ULID.
- `author` is the full `UserSummary` snapshot.
- `content` is at most 4000 Unicode code points.
- `embeds` is a JSON array of up to 10 validated embeds.
- `attachments` contains up to 10 uploaded files with metadata and API URLs.
- `reactions` aggregates one summary per emoji with `count` and viewer-relative
  `me`.
- `mentions` contains full `UserSummary` snapshots parsed from content.
- `reply_to` is a soft message ID or `null`; a missing parent is not an error.
- `mention_everyone` is true only when the author was allowed to use it.
- `created_at`/`edited_at` use the protocol millisecond timestamp form.
- `nonce` is stored for idempotency and never returned.

## Creation and idempotency

`POST /messages` requires `nonce`: 16–128 printable ASCII characters, unique per
author for the life of the nest (the protocol requires at least 24 hours).

- New message: `201` with the committed message.
- Same author + nonce + equivalent channel/content/embeds/reply: `200` with the
  original message and ID.
- Same nonce with different content: `409 nonce_conflict`, with
  `details.message_id` pointing at the original.
- A whitespace-only message with no embeds and no attachments is `400 invalid_request`.
- `attachment_ids` accepts up to 10 unique IDs uploaded by the same member in the
  same channel and not yet attached. Files are linked in the message transaction.
- The first `@username` mentions become embedded user summaries. Unknown
  usernames stay plain text.
- `@everyone` requires `MENTION_EVERYONE`, resolved from the default and
  assigned roles and channel overwrites. Unauthorized `@everyone` stays plain
  text and sets no flag.
- Role mentions are not emitted: the pinned message schema has no role-mention
  payload. The `mentionable` flag is stored for later.
- `slowmode_seconds` enforces a per-author delay in one channel and returns
  `429 rate_limited` with `Retry-After`/`details.retry_after`.
- A process-local limit of 120 message sends per member per minute returns the
  same `429` shape. This is a server policy limit, not a protocol field.

## Embeds

Embeds are validated before storage:

- Up to 10 per message.
- `type` matches `^[a-z][a-z0-9_]*$`; unknown types are stored unchanged.
- `url` and `preview_url` must be absolute HTTPS URLs with no credentials.
- Width/height are 1–20000; title ≤256; rating ≤32.
- `gif` requires `provider`, `provider_id`, `preview_url`, `width`, `height`,
  `title`, and `rating`.
- The nest never downloads, proxies, or re-hosts provider media.

## Attachments

Upload first, then attach the returned IDs to a message.

1. `POST /api/v1/channels/{channel_id}/attachments` with
   `multipart/form-data` and one `file` part.
2. The response is `201 Attachment` with `message_id: null`.
3. `POST .../messages` with `attachment_ids`; the committed message contains
   the attachments with `message_id` set.

Rules:

- The advertised `limits.attachment_mb` is 25 MiB. Oversized uploads return
  `413 payload_too_large`; unsupported media types return `415`.
- Filenames are sanitized to a single path component; control characters and
  empty names are rejected. Client filenames never become storage paths.
- Files are stored under opaque server-generated keys with mode 0600 and are
  never exposed. `Attachment.url` is `/api/v1/attachments/{attachment_id}`.
- PNG/JPEG/GIF images get `width`/`height`; other files have null dimensions.
  Thumbnails are not in the pinned contract and are not generated.
- `GET /api/v1/attachments/{attachment_id}` requires bearer auth. Attached files
  require `VIEW_CHANNEL`; unattached files are uploader-only. Hidden or unknown
  files return `404`.
- Downloads stream as `application/octet-stream` with a safe
  `Content-Disposition`, `Cache-Control: private, no-store`, and `nosniff`.
- Unattached uploads are pruned after 24 hours. Message, channel, and prune
  deletions queue storage keys in `pending_file_deletions`; a background worker
  retries file removal with backoff. Files are never unlinked inline.

## Reactions

`PUT` and `DELETE` on
`/api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me`
add and remove the authenticated member's reaction.

- Both operations are idempotent and return `204`.
- The emoji path segment is percent-decoded UTF-8, 1–64 code points, and compared
  exactly. No normalization, case folding, or variation-selector stripping is
  performed. Control characters are rejected.
- Requires `VIEW_CHANNEL` and `SEND_MESSAGES`; unknown or hidden messages return
  `404`.
- `Message.reactions` has one `ReactionSummary` per emoji with `count` and
  viewer-relative `me`.
- `reaction.add`/`reaction.remove` are emitted only when the reaction set
  actually changed, with the count after the change.

## Pagination

`GET /messages` uses an opaque, channel-bound cursor:

- `limit` 1–100, default 50.
- At most one of `before`, `after`, `around`; two selectors return
  `400 invalid_request`.
- `before` returns older messages, `after` newer, `around` a centered window.
- Items are always oldest-to-newest by `(created_at, id)`.
- `page.prev` walks older and `page.next` walks newer.
- A malformed cursor, a cursor from another channel, or an evicted cursor
  returns `400 invalid_cursor` with `details.parameter`.
- Omitting selectors returns the newest page.
- Cursors are validated against the channel and the referenced message must
  still exist.

## Edits and deletes

- The author may edit/delete their own message.
- `MANAGE_MESSAGES` permits editing/deleting any visible message, resolved from
  the member's roles and channel overwrites.
- `PATCH` replaces `content` and/or `embeds`; omitted fields are unchanged.
- Attachments are immutable in v1.
- Every successful edit sets `edited_at`, even if the payload is identical.
- Empty content is allowed only when embeds are present after the edit.
- `DELETE` is idempotent for a visible channel: an absent message still returns
  `204`. Deleting a message removes mentions, reactions, and attachment rows;
  attachment files are queued for asynchronous deletion.
- Replies keep a dangling `reply_to`; clients render “original message deleted”.

## Retention

An owner may enable a global message cap through
`GET/PATCH /api/v1/nest/retention`. Retention is off by default and evicts the
oldest messages across all channels in asynchronous batches.

- Eviction order is `(created_at, id)`; the cap is soft and may briefly exceed
  `max_messages` by one batch.
- A successful new message signals the worker without delaying the response. An
  idempotent nonce replay does not signal.
- Eviction cascades to mentions, reactions, and attachment rows; attachment
  files enter `pending_file_deletions` for the cleanup worker.
- Each affected channel receives one `messages.pruned` event per batch with the
  oldest surviving message ID, or `null` when the channel is empty.
- Cursors pointing at evicted messages return `400 invalid_cursor`, as they do
  for any missing message.
- See `docs/retention.md` for the settings, API, and disk-reclamation rules.

## Gateway events

After a committed mutation the nest publishes:

| Event | Data |
|---|---|
| `message.create` | the exact REST `Message` object |
| `message.update` | the full replacement `Message` object |
| `message.delete` | `{channel_id, message_id}` |
| `reaction.add` | `{channel_id, message_id, user_id, emoji, count}` |
| `reaction.remove` | `{channel_id, message_id, user_id, emoji, count}` |
| `messages.pruned` | `{channel_id, before_message_id, deleted_count}` |

- No event is published for an idempotent nonce replay, an absent delete, or an
  unchanged reaction.
- Events are published after the store transaction and before the REST response
  completes.
- Message and reaction events are channel-scoped. The gateway delivers them only
  to user streams that currently hold `VIEW_CHANNEL`, and replay re-checks the
  resuming member's viewable-channel set.
- Reaction events carry the count after the change; `count` may be `0` after a
  removal. Clients set `me` from `user_id`.
- Attachments travel inside message events; v1 has no standalone attachment
  event.
- `messages.pruned` is emitted by the retention worker, not by a REST handler,
  after an eviction batch commits. It is channel-scoped, carries the oldest
  surviving boundary (or `null`), and is never emitted while retention is
  disabled.
- Typing events are not emitted yet.
- Users who have never connected have no gateway stream; they refetch through
  REST.

## Protocol gaps

- The pinned contract has no read-state/unread REST or gateway surface. No
  endpoint or field was invented.
- `typing.start` has a dispatch schema but no client opcode or REST trigger in
  v1. The event is not emitted until the protocol defines a trigger.
- Role mentions: the `mentionable` flag exists, but the pinned message schema
  carries only user summaries, so role mentions are not emitted.
- There is no thumbnail field; only image width/height are stored.
- `Message.reactions[].me` is viewer-specific, while message events are
  broadcast. The event object uses the actor's view; reaction events carry
  `user_id` so clients can correct their own `me` state.

## Limits and security

- Content/embeds are validated before writes; SQL remains parameterized.
- Uploads are limited to 25 MiB per file and 30 uploads per member per minute.
  Filenames are sanitized, content types are allowlisted, and storage keys are
  never exposed.
- Attachment files are deleted through the retry queue, never inline in the
  request path. Unattached uploads are pruned after 24 hours.
- Nonces are not secrets and are never returned.
- Message content and event payloads never include access/refresh tokens,
  signatures, storage keys, or nonce values.
- Gateway events use the same representation as REST to avoid schema drift.
- Rate limits are process-local; a multi-instance deployment needs a shared
  limiter.
