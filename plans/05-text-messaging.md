# N05 — Text messaging

Status: complete
Goal: add the message schema, ULID IDs, channel message REST API, cursor
pagination, nonce idempotency, slowmode, edits/deletes, mention parsing, embeds,
and `message.*` gateway dispatches.
Prerequisites: N04 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/messages.md`, `spec/docs/events.md` sections 6–8, and the message
operations in `spec/openapi/nest.v1.yaml`.

## Protocol gaps recorded before coding

- The pinned contract has no read-state/unread REST or gateway surface. N05
  does **not** invent endpoints or fields; read states remain a documented gap.
- `typing.start` exists as a server dispatch schema, but v1 has no client
  opcode or REST endpoint that triggers typing. N05 does not invent one; the
  event remains unimplemented.
- Attachments and reactions are N08. Message responses return empty
  `attachments`/`reactions` arrays, and non-empty `attachment_ids` are rejected
  as unknown attachments until N08.
- Role mentionability is N07. N05 supports `@everyone` (owner only under the
  N03/N05 permission stub) and `@username`; unsupported mentions stay plain
  text.

## Tasks (5 max)

- [x] **Task 1 — Message schema and store.**
  - Migration `0004_messages`: `messages` and `message_mentions` with channel/author foreign keys, `(channel_id, created_at, id)` ordering, unique `(author_id, nonce)`, embeds JSON, soft `reply_to`, and mention cascades.
  - Store methods: create with mentions, get by ID, get by author/nonce, update content/embeds/mentions, delete, last author send time, and paged list by before/after/around.
  - Return author and mention user summaries with messages; keep embeds as raw JSON arrays.
  - Tests: create/update/delete, nonce uniqueness, mention cascade, ordering, all pagination selectors.

- [x] **Task 2 — Message domain validation and idempotency.**
  - Validate, trim where appropriate, enforce rune limits, embeds, reply IDs, nonce shape, and non-empty content/embed payloads.
  - Implement nonce replay semantics: same content returns the original with `200`; different content returns `409 nonce_conflict` with the original message ID.
  - Enforce channel slowmode with `429 rate_limited` and `retry_after`.
  - Parse `@username` mentions into full `UserSummary` snapshots and `@everyone` only for members with `MENTION_EVERYONE`.
  - Validate gif embeds: HTTPS URLs, required gif fields, sizes, titles, and ratings; unknown types are stored unchanged.
  - Tests: limits, embeds, nonces, slowmode, mentions, idempotent replay.

- [x] **Task 3 — Message REST API.**
  - `GET/POST /api/v1/channels/{channel_id}/messages` and `GET/PATCH/DELETE /api/v1/channels/{channel_id}/messages/{message_id}`.
  - Enforce `VIEW_CHANNEL` (hidden/unknown -> `404`), `SEND_MESSAGES`, author-or-`MANAGE_MESSAGES` edits/deletes, and the temporary member baseline update to include `SEND_MESSAGES`.
  - Implement `limit` 1–100 (default 50), one of `before`/`after`/`around`, scope-bound opaque cursors, and `400 invalid_request`/`invalid_cursor`.
  - Keep delete idempotent for a visible channel; missing messages return `404` only when the channel is hidden/unknown.
  - Tests: send/replay/edit/delete, permissions, pagination walks, around, invalid cursors, reply soft references.

- [x] **Task 4 — Gateway message events.**
  - Publish `message.create` and `message.update` with the exact REST `Message` object, and `message.delete` with `{channel_id,message_id}`.
  - Do not publish events before the transaction commits; tolerate a closed hub without failing the REST mutation.
  - Keep the current nest-scoped `Publish` behavior; all authenticated members have `VIEW_CHANNEL` under the stub. N07 must replace it with channel audience filtering at enqueue and replay.
  - Tests: event payload equality, delete payload, sequence advancement, closed-hub behavior.

- [x] **Task 5 — Docs and hand-off.**
  - Add `docs/messages.md`; update architecture, permissions/auth notes, README, PLAN, and PROGRESS.
  - Record the read-state, typing-trigger, attachment, and role-mention gaps.
  - Run `make check`, `go test -race ./...`, `make spec-check`, Docker build/start, and a real-binary smoke test.
  - Stop at the N05 boundary.

## Acceptance criteria

- Message JSON matches the pinned `Message` schema exactly, including empty arrays, null `reply_to`/`edited_at`, and millisecond timestamps.
- Nonce replay is idempotent for 24h+; conflicting content returns `409 nonce_conflict`.
- Before/after/around pagination is stable, scoped to one channel, and returns oldest-to-newest items.
- Slowmode returns `429 rate_limited` with `Retry-After` and `retry_after`.
- Mentions embed `UserSummary` snapshots; unauthorized `@everyone` stays plain text.
- Author or `MANAGE_MESSAGES` can edit/delete; hidden channels look absent.
- Gateway events use the same message representation as REST and preserve sequence ordering.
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
- Real-binary smoke test: register → room/channel → send → list → edit → delete.

## Stop rule

Do not start N06. Update `docs/PROGRESS.md` with a complete hand-off and stop.
