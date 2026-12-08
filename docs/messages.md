# Messages — Huginn Nest

Status: N05 implementation, pinned to `huginn-protocol` `1.0.0-rc.1`.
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

Unknown channels, invalid channel IDs, hidden channels, and messages from another
channel look absent (`404`). Malformed path IDs return `400 invalid_request`.
JSON bodies require `Content-Type: application/json`.

## Message shape

The response matches the pinned `Message` schema:

- `id` is a server-generated `msg_` ULID.
- `author` is the full `UserSummary` snapshot.
- `content` is at most 4000 Unicode code points.
- `embeds` is a JSON array of up to 10 validated embeds.
- `attachments` and `reactions` are empty arrays until N08.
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
- A whitespace-only message with no embeds is `400 invalid_request`.
- `attachment_ids` are rejected until attachments land in N08.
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
  `204`. Deleting a message removes mentions now; attachments/reactions follow
  in N08.
- Replies keep a dangling `reply_to`; clients render “original message deleted”.

## Gateway events

After a committed mutation the nest publishes:

| Event | Data |
|---|---|
| `message.create` | the exact REST `Message` object |
| `message.update` | the full replacement `Message` object |
| `message.delete` | `{channel_id, message_id}` |

- No event is published for an idempotent nonce replay or an absent delete.
- Events are published after the store transaction and before the REST
  response completes.
- Events are channel-scoped. The gateway delivers them only to user streams
  that currently hold `VIEW_CHANNEL`, and replay re-checks the resuming member's
  viewable-channel set. Hidden channels' events are never delivered.
- Reactions, typing, and retention-prune events are not emitted yet.
- Users who have never connected have no gateway stream; they refetch through
  REST.

## Protocol gaps recorded in N05

- The pinned contract has no read-state/unread REST or gateway surface. No
  endpoint or field was invented.
- `typing.start` has a dispatch schema but no client opcode or REST trigger in
  v1. The event is not emitted until the protocol defines a trigger.
- Attachments and reactions are N08; responses use empty arrays and non-empty
  attachment IDs are rejected.
- Role mentions: the `mentionable` flag exists, but the pinned message schema
  carries only user summaries, so role mentions are not emitted.

## Limits and security

- Content/embeds are validated before writes; SQL remains parameterized.
- Nonces are not secrets and are never returned.
- Message content and event payloads never include access/refresh tokens,
  signatures, storage keys, or nonce values.
- Gateway events use the same representation as REST to avoid schema drift.
- Rate limits are process-local; a multi-instance deployment needs a shared
  limiter.
