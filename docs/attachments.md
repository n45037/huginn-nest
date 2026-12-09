# Attachments and reactions — Huginn Nest

Status: N08 implementation, pinned to `huginn-protocol` `1.0.0-rc.1`.
Normative sources: `spec/docs/messages.md` sections 6–8,
`spec/docs/events.md` section 7, the Attachments/Reactions operations in
`spec/openapi/nest.v1.yaml`, and the attachment/reaction/message schemas.

## Attachments

Upload first, then attach the returned IDs to a message.

| Method | Path | Requirement |
|---|---|---|
| POST | `/api/v1/channels/{channel_id}/attachments` | `VIEW_CHANNEL` + `SEND_MESSAGES` |
| GET | `/api/v1/attachments/{attachment_id}` | bearer auth + visibility rules |

The upload request is `multipart/form-data` with exactly one `file` part. The
response is `201` with `message_id: null` until the ID is used in a message
create request.

```json
{
  "id": "att_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "message_id": null,
  "filename": "photo.png",
  "content_type": "image/png",
  "size_bytes": 18432,
  "width": 640,
  "height": 480,
  "url": "/api/v1/attachments/att_01ARZ3NDEKTSV4RRFFQ69G5FAV"
}
```

### Limits and validation

- The advertised `limits.attachment_mb` is **25 MiB** per file. Oversized files
  return `413 payload_too_large`.
- A process-local limit of **30 uploads per member per minute** returns
  `429 rate_limited` with `Retry-After`.
- Only one file part is accepted. Missing, duplicate, or unreadable parts return
  `400 invalid_request`.
- Filenames are reduced to a single path component, trimmed, and bounded to 255
  characters. Control characters, empty names, `.` and `..` are rejected.
- Content types are allowlisted:
  - images: `image/png`, `image/jpeg`, `image/gif`
  - video: `video/mp4`, `video/webm`, `video/quicktime`
  - audio: `audio/mpeg`, `audio/ogg`, `audio/wav`, `audio/mp4`
  - documents: `application/pdf`, `application/zip`, `application/gzip`,
    `text/plain`
- If the part declares no type or `application/octet-stream`, the server sniffs
  the first bytes and uses the detected type when allowed.
- PNG/JPEG/GIF images are decoded for width/height; a declared image that cannot
  be decoded is rejected with `415`. Other types have null dimensions.
- Thumbnails are not in the pinned contract and are not generated.

### Storage

Files live under `data/attachments/` with mode 0600; the directory is 0700.
Storage keys are 24 random bytes encoded as base64url and are never exposed in
API responses, logs, or events. Client filenames are metadata only.

### Download

- Attached files require `VIEW_CHANNEL` on the message's channel. Hidden or
  unknown files return `404`.
- An unattached file may be downloaded only by its uploader.
- Responses stream `application/octet-stream` with
  `Content-Disposition: attachment; filename=...`,
  `Cache-Control: private, no-store`, and `X-Content-Type-Options: nosniff`.
- A missing file on disk is treated as `404`; storage keys are not logged in the
  response.

### Cleanup

- Unattached uploads are pruned after 24 hours.
- Message, channel, and prune deletions insert storage keys into
  `pending_file_deletions` in the same transaction as the metadata change.
- `attachments.CleanupWorker` drains due rows every 30 seconds. A successful
  unlink removes the row; failures increment `attempts` and schedule an
  exponential backoff capped at one hour.
- Files are never unlinked inline in a request path. The worker also runs one
  pass immediately at startup, so a restart drains leftovers.

## Message attachments

`POST /api/v1/channels/{channel_id}/messages` accepts up to 10 unique
`attachment_ids` uploaded by the same member in the same channel and not yet
attached. The IDs are linked in the message transaction; any unavailable ID
rolls the message back.

- Content may be empty when at least one attachment or embed is present.
- `Message.attachments` carries the full attachment objects with `message_id`
  set and `url` populated.
- Nonce replay equality includes the attachment ID set. Reusing a nonce with
  different attachments returns `409 nonce_conflict`.
- Attachments are immutable on edit.
- Deleting a message cascades the attachment rows and queues the files.
- There is no attachment reuse across messages in v1.

## Reactions

`PUT` and `DELETE` on
`/api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me` add
and remove the authenticated member's reaction.

- Both operations are idempotent and return `204`.
- The path segment is percent-decoded UTF-8, 1–64 code points, and compared
  exactly. Variation selectors are not stripped; `👍` and `👍️` are distinct.
- Control characters and invalid UTF-8 are rejected.
- Requires `VIEW_CHANNEL` and `SEND_MESSAGES`; unknown or hidden messages return
  `404`.
- `Message.reactions` aggregates one summary per emoji:
  ```json
  { "emoji": "👍", "count": 2, "me": true }
  ```
- `me` is relative to the authenticated member for REST responses.
- `reaction.add` and `reaction.remove` carry
  `{channel_id, message_id, user_id, emoji, count}` after the change. No event is
  emitted when the reaction set did not change. `count` may be `0` after a
  removal.
- Reaction events are channel-scoped and use the same audience filtering as
  messages. A message delete emits no separate reaction events.

## Gateway events

| Event | Data | Audience |
|---|---|---|
| `message.create` | exact REST `Message` | channel viewers |
| `message.update` | full replacement `Message` | channel viewers |
| `message.delete` | `{channel_id, message_id}` | channel viewers |
| `reaction.add` | `{channel_id, message_id, user_id, emoji, count}` | channel viewers |
| `reaction.remove` | `{channel_id, message_id, user_id, emoji, count}` | channel viewers |

Attachment changes travel inside message events; there is no standalone
attachment event. `Message.reactions[].me` is viewer-specific, but message events
are broadcast: the event object uses the actor's view, and reaction events carry
`user_id` so each client can correct its own `me` state.

## Data model

Migration `0007_attachments_reactions` adds:

- `attachments`: ID, nullable message ID, channel, uploader, filename, content
  type, size, opaque storage key, width/height, created timestamp. Cascades on
  message, channel, or user deletion.
- `reactions`: message/user/emoji primary key with cascade on message or user.
- `pending_file_deletions`: storage key, attempts, next attempt time, created
  timestamp.

## Protocol gaps

- No thumbnail field; only width/height are stored.
- No standalone reaction-list endpoint; reactions are part of `Message`.
- No standalone attachment event; message events carry attachment changes.
- No upload chunking/resume; the whole file is one multipart request.
- No content-type allowlist is specified by the protocol; the nest's list is an
  implementation policy.

## Out of scope

- Thumbnail generation.
- Attachment reuse or reference counting.
- Resumable/chunked uploads.
- Virus scanning or external moderation services.
- Reaction pagination or user lists.
