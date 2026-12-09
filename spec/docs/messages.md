# Messages

Status: draft, v1. Defines message creation, pagination, edits, deletes,
mentions, embeds, attachments, reactions, and typing indicators. Schemas live
under `../schemas/nest/`; shared transport and error rules live in
`conventions.md`.

All IDs, tokens, and hostnames in examples are test-only values.

## 1. Ordering and pagination

Messages are ordered oldest to newest by `(created_at, id)`. `MessageListResponse`
returns `items` in that order and a `page` envelope.

`GET /api/v1/channels/{channel_id}/messages` accepts:

- `limit` from 1 to 100; default 50.
- `before`, `after`, or `around`: one opaque cursor, at most one per request.

Rules:

- `before` returns messages older than the cursor, newest page first, then the
  server reverses the page so `items` is still oldest to newest.
- `after` returns messages newer than the cursor in ascending order.
- `around` returns a window centered on the cursor, oldest to newest. The exact
  split is implementation-defined but SHOULD be roughly half before and half
  after.
- At most one selector is allowed; two or more return `400 invalid_request`.
- An unknown, expired, or mismatched cursor returns `400 invalid_cursor`.
- A walk MUST NOT skip or duplicate messages short of concurrent deletion.
- `page.prev` walks toward older messages and `page.next` toward newer ones.
- A client that wants the newest page omits all selectors.

`around` is intended for jump-to-message and search results, not for normal
scrolling.

## 2. Creation and idempotency

`POST /api/v1/channels/{channel_id}/messages` requires `VIEW_CHANNEL` and
`SEND_MESSAGES`.

- `nonce` is required: 16 to 128 printable ASCII characters, unique per author.
  It is not a secret and is never returned in the message.
- The server deduplicates by `(author_id, nonce)` for at least 24 hours. A retry
  with the same nonce and equivalent content returns the original message with
  `200` and the original ID.
- The first successful create returns `201`.
- Reusing a nonce with different content returns `409 nonce_conflict`.
- `content` may be empty only when at least one embed or attachment is present.
  Whitespace-only content with no other payload returns `400 invalid_request`.
- Content is limited by the smaller of 4000 Unicode code points and the nest's
  advertised `limits.message_length`.
- `reply_to` is a soft reference. If the parent is missing, the message is still
  returned and clients render "original message deleted".
- `attachment_ids` must refer to files uploaded by the same member that are not
  yet attached to another message. Unknown or foreign IDs return
  `400 invalid_request`; the message is not created.
- A channel with `slowmode_seconds > 0` rejects a second message from the same
  author before the delay expires with `429 rate_limited` and `retry_after`.
- The response `Message` is the authoritative representation, including parsed
  mentions and aggregated reactions.

## 3. Edits and deletes

`PATCH /api/v1/channels/{channel_id}/messages/{message_id}`:

- The author may edit their own message.
- A member with `MANAGE_MESSAGES` may edit any message in a channel they can
  view.
- `content`, `embeds`, or both may be replaced. Attachments cannot be changed.
- Editing sets `edited_at` to the server time. A no-op edit still updates
  `edited_at`.
- Unknown message IDs, hidden channels, and messages the caller cannot view
  return `404 not_found`.

`DELETE /api/v1/channels/{channel_id}/messages/{message_id}`:

- The author or a member with `MANAGE_MESSAGES` may delete.
- The response is idempotent `204`; deleting an already-absent message still
  succeeds if the channel is visible.
- Deleting a message cascades to its reactions, mentions, and attachments.
  Attachment files are queued for deferred removal.
- Replies are not deleted; their `reply_to` becomes dangling.

## 4. Mentions

The server parses mentions from `content`; clients do not send a mention list.

- `mentions` contains the user summaries mentioned in the message. v1 keeps the
  full `UserSummary` snapshot rather than bare IDs so clients can render a
  mention without an extra request; clients MUST treat the embedded summary as
  a snapshot, not as the current profile.
- `mention_everyone` is true only when `@everyone` is present and the author had
  `MENTION_EVERYONE` at send time.
- Mentioning a role marked `mentionable` is allowed for members who can send.
  Mentioning a non-mentionable role requires `MENTION_EVERYONE`.
- A mention that the author may not use does not fail the message; it is
  rendered as plain text and is absent from `mentions`.
- Gateway notification fan-out is defined with the message events.

## 5. Embeds

v1 defines the `gif` embed type. The nest validates every embed before storing:

- `type` is allowlisted. Unknown types are stored unchanged and ignored by older
  clients.
- `url` and `preview_url` MUST be absolute HTTPS URLs. HTTP, `data:`, `file:`,
  and relative URLs are rejected with `400 invalid_request`.
- URLs and titles are bounded by the schema limits; HTML is never accepted.
- For `gif`, `provider`, `provider_id`, `preview_url`, `width`, `height`,
  `title`, and `rating` are required.
- The nest MUST NOT download, proxy, cache, or re-host provider media. Clients
  load the remote URL directly and handle removed or expired media gracefully.
- A client SHOULD offer a setting to not autoplay external media, because
  loading a provider URL exposes the user's IP address.
- Content-rating checks are a UI and policy feature, not a security boundary.

## 6. Attachments

Upload first, then attach the returned IDs to a message.

1. `POST /api/v1/channels/{channel_id}/attachments` with
   `multipart/form-data` and one `file` part. Requires `VIEW_CHANNEL` and
   `SEND_MESSAGES`.
2. The response is `201 Attachment` with `message_id` equal to `null`.
3. `POST .../messages` with `attachment_ids`. The final message includes the
   attachments with `message_id` set.

Rules:

- The file size limit is the nest's advertised `limits.attachment_mb`. An
  oversized upload returns `413 payload_too_large`.
- Implementations MUST enforce an allowlist or denylist, reject path traversal
  and control characters in filenames, and never trust the client media type.
- The server stores files outside the web root under an opaque storage key and
  never exposes that key.
- `Attachment.url` SHOULD be an absolute API path beginning with `/api/v1/`.
  Clients resolve it against the nest base URL from discovery. An absolute
  HTTPS URL remains valid for deployments that serve files from a dedicated
  origin. A client MUST accept both forms.
- `width` and `height` are populated for images and are `null` otherwise.
- `GET /api/v1/attachments/{attachment_id}` requires bearer auth and
  `VIEW_CHANNEL` on the owning message's channel. The uploader may download an
  unattached file. Hidden or unknown files return `404 not_found`.
- Download responses SHOULD send `Content-Disposition: attachment` with a safe
  filename and `Cache-Control: private, no-store`.
- An unattached upload MAY be deleted by the server after 24 hours. Clients must
  upload again if attaching fails after that window.
- Attachment reuse across messages is not supported in v1.

## 7. Reactions

`PUT` and `DELETE` on
`/api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me`
add and remove the authenticated member's reaction.

- Both operations are idempotent and return `204`.
- The emoji path segment is percent-encoded UTF-8 and is at most 64 Unicode
  code points after decoding. Servers compare the exact decoded string; they
  MUST NOT normalize, fold, or strip variation selectors. A client that sends
  `👍` and `👍️` is using two distinct keys.
- Requires `VIEW_CHANNEL` and `SEND_MESSAGES`.
- The response `Message.reactions` contains one `ReactionSummary` per emoji with
  `count` and `me`.
- Unknown or hidden messages return `404 not_found`.
- Reaction updates are delivered through gateway events.

## 8. Typing indicators

`POST /api/v1/channels/{channel_id}/typing` signals that the authenticated
member is composing in a visible channel.

- The request has no body and returns `204`.
- Requires `VIEW_CHANNEL` and `SEND_MESSAGES`.
- Unknown or hidden channels return `404 not_found`, matching message reads.
- The endpoint is rate-limited per member and channel. A client SHOULD send at
  most one request every few seconds while the composer is active and MUST NOT
  send one per keystroke. A `429 rate_limited` response is advisory; the client
  backs off and continues composing.
- The server emits `typing.start` to members who can view the channel. The
  event is not persisted and does not consume a message sequence. `expires_at`
  is authoritative; servers SHOULD use a window of 5 to 10 seconds.
- A client MAY suppress its own typing event and MUST ignore stale replayed
  events whose `expires_at` has passed.

## 9. Gateway events

Message, reaction, attachment, and typing changes produce gateway dispatches.
The canonical payloads and audience rules are in [`events.md`](events.md):
`message.create`, `message.update`, `message.delete`, `reaction.add`,
`reaction.remove`, `typing.start`, and `messages.pruned`.

- `message.create` and `message.update` carry the same `Message` object as the
  REST API. `message.update` is a full replacement, not a patch.
- The gateway sends channel events only to members with `VIEW_CHANNEL`.
- A message delete removes its reactions, mentions, and attachments; no separate
  reaction events are emitted for it.
- Attachment changes are carried by the owning message event. v1 has no
  standalone attachment event.
- Clients must ignore unknown events and still advance their sequence.
