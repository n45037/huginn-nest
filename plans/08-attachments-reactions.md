# N08 — Attachments and reactions

Status: complete
Goal: add attachment upload/download with a safe on-disk store, attach uploaded
files to messages, aggregate and mutate reactions, emit `reaction.*` gateway
events, and drain attachment file deletions through a retry queue.
Prerequisites: N07 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/messages.md` sections 6–8, `spec/docs/events.md` sections 7 and 10,
the Attachments/Reactions operations in `spec/openapi/nest.v1.yaml`,
`spec/schemas/nest/attachment.yaml`, `reaction.yaml`,
`message-create-request.yaml`, and `message.yaml`.

## Protocol gaps recorded before coding

- The pinned contract has **no thumbnail field**. N08 stores `width`/`height`
  for PNG/JPEG/GIF images and does not generate thumbnails.
- There is **no standalone reaction-list endpoint**. Reactions are returned in
  the `Message.reactions` array only; the add/remove endpoints mutate `@me`.
- `Message.reactions[].me` is viewer-specific, but `message.create` /
  `message.update` are broadcast. N08 renders `me` relative to the actor whose
  request produced the message object; reaction events carry `user_id` so every
  client can correct its own `me` state. This ambiguity is recorded.
- Attachment content types are implementation policy. N08 uses a conservative
  allowlist and always downloads as `application/octet-stream` with
  `Content-Disposition: attachment` and `nosniff`.
- Unattached uploads MAY be deleted after 24 hours; N08 implements that through
  the same pending-file-deletion queue and worker.
- Fiber has one global request-body limit. N08 raises it to the attachment
  maximum plus multipart overhead and keeps JSON bodies bounded by a middleware
  check.

## Tasks (5 max)

- [x] **Task 1 — Attachment schema, storage service, and cleanup worker.**
  - Migration `0007_attachments_reactions`: `attachments`, `reactions`, and `pending_file_deletions`.
  - `internal/attachments.Storage`: opaque 0600 files under `data/attachments`, size-limited save, validated-key open/delete, no client path use.
  - `internal/attachments.Service`: filename sanitization, allowlisted content types, image dimensions, metadata insert, cleanup on failure.
  - Store: attachment create/get/batch-by-message, pending deletion enqueue/due/complete/retry, unattached prune, and channel-delete file queueing.
  - Cleanup worker with interval, per-file retry backoff, explicit shutdown, and tests for success/failure/prune.

- [x] **Task 2 — Upload and download HTTP.**
  - `POST /api/v1/channels/{channel_id}/attachments` multipart `file` part; `VIEW_CHANNEL` + `SEND_MESSAGES`.
  - Validate exactly one file part, filename traversal/control characters, declared media type allowlist, and the advertised 25 MiB limit.
  - `GET /api/v1/attachments/{attachment_id}` bearer auth, attached-file `VIEW_CHANNEL`, uploader-only unattached download, 404 for hidden/unknown.
  - Stream with `application/octet-stream`, safe `Content-Disposition`, `Cache-Control: private, no-store`, and `nosniff`.
  - Per-user upload rate limit; raise the global body cap and keep JSON bodies bounded.
  - Tests: success, missing/duplicate part, wrong media type, oversized, traversal filename, hidden channel, unattached uploader access, missing file.

- [x] **Task 3 — Message attachments.**
  - Replace the N05 attachment rejection with validated `attachment_ids` (max 10, unique, same uploader, same channel, unattached).
  - Attach files in the message insert transaction; roll back on any unavailable ID.
  - Hydrate `Message.attachments` for create/replay/get/list/update and include it in REST and gateway payloads.
  - Include attachment IDs in nonce-replay equality; conflicting IDs return `409 nonce_conflict`.
  - Queue file deletions transactionally on message delete; queue channel-delete files.
  - Tests: create with attachments, empty content with attachments, replay/conflict, unavailable IDs, delete queue, hydration, message JSON shape.

- [x] **Task 4 — Reactions.**
  - `PUT`/`DELETE /api/v1/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me`, both idempotent `204`.
  - Validate percent-decoded UTF-8 emoji, 1–64 code points, exact string comparison, no control characters.
  - Require `VIEW_CHANNEL` + `SEND_MESSAGES`; unknown/hidden messages return `404`.
  - Store add/remove with exact counts; hydrate `Message.reactions` with `count` and viewer-relative `me`.
  - Emit `reaction.add`/`reaction.remove` with `{channel_id,message_id,user_id,emoji,count}` on actual changes through the channel audience.
  - Tests: add/remove/idempotency, counts and `me`, multiple users, hidden/unknown, emoji validation, gateway events, no event on no-op, cascade on message delete.

- [x] **Task 5 — Docs, verification, and hand-off.**
  - Add `docs/attachments.md`; update messages/gateway/security/architecture/deployment/README/PLAN/PROGRESS.
  - Run `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`, Docker build/start, and a real-binary smoke test covering upload, attach, download, reactions, events, and cleanup.
  - Stop at the N08 boundary.

## Acceptance criteria

- Uploads are stored under opaque server-generated keys; client filenames never become paths.
- Oversized files return `413 payload_too_large`; disallowed types return `415 unsupported_media_type`.
- Attachment JSON matches the pinned schema, including null `message_id`, dimensions, and `/api/v1/attachments/{id}` URLs.
- Downloads require authentication and the correct channel visibility; unattached files are uploader-only.
- Messages accept up to 10 uploaded attachment IDs in the same channel; conflicting nonce replays return `409 nonce_conflict`.
- Message JSON includes non-null `attachments` and `reactions` arrays.
- Reaction add/remove is idempotent, exact-string emoji-keyed, and emits events only on change.
- Deleted message/channel attachment files are queued, never deleted inline; the worker retries with backoff.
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

Results on 2026-12-09:

- `make check`: green (vet, golangci-lint 0 issues, tests, build).
- `go test -race ./...`: green.
- `make spec-check`: contract check passed, manifest verified.
- `git diff --check`: clean.
- Docker image built; container health became `healthy`.
- Real-binary smoke test: register owner/member → upload PNG (dimensions, `message_id: null`, URL) → unattached uploader-only download → member upload → message with empty content + `attachment_ids` → foreign attachment `400` → member attached download `200` → gateway `reaction.add`/`reaction.remove` with counts → `me` in message JSON → default-role view removal hides the attachment (`404`) → restore → message delete queues one file (`pending=1`, two files on disk) → restart drains the queue (`pending=0`, one remaining unattached file).

## Stop rule

Do not start N09. Update `docs/PROGRESS.md` with a complete hand-off and stop.
