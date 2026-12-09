# PROGRESS.md — Huginn Nest

Updated: 2026-12-09 by OpenCode (N08 attachments and reactions)

## Hand-off

- **Last session:** 2026-12-09 — completed N08 end to end.
- **Current chunk:** N08 — Attachments and reactions. **Status: complete.** Do not start N09 until a new session is instructed.
- **Next chunk:** N09 — Message retention and disk management. Its file `plans/09-retention.md` is not materialized yet; materialize it from the master plan before coding.
- **Build/test:** `make check` is green (go vet, golangci-lint v2.15.0 with 0 issues, `go test ./...`, build). `go test -race ./...` is green. `make spec-check` passes. The Docker image builds and a container starts healthy. A real-binary smoke test covered upload, attach, download, reactions, gateway events, hidden access, and restart cleanup. CI run `48258836682` passed on `main` for the N08 push.
- **What works:**
  - All N01–N07 behavior remains.
  - Migration `0007_attachments_reactions`: `attachments`, `reactions`, and `pending_file_deletions`.
  - `internal/attachments`:
    - Opaque 24-byte base64url storage keys under `data/attachments`; files 0600, directory 0700.
    - 25 MiB save limit, temp-file write + rename, validated-key open/delete, no client path use.
    - Filename sanitization to one component; control characters and `.`/`..` rejected.
    - Content-type allowlist (PNG/JPEG/GIF, MP4/WebM/QuickTime, MPEG/OGG/WAV/MP4 audio, PDF/ZIP/GZIP/text).
    - Missing/`application/octet-stream` types are sniffed from the first 512 bytes.
    - PNG/JPEG/GIF dimensions decoded; invalid images rejected.
    - Metadata insert failure or invalid image removes the stored file.
  - HTTP:
    - `POST /api/v1/channels/{channel_id}/attachments` with one `file` part; `VIEW_CHANNEL` + `SEND_MESSAGES`.
    - 25 MiB limit (`413`), allowlist (`415`), 30 uploads per member per minute (`429`).
    - `GET /api/v1/attachments/{attachment_id}` with bearer auth; attached files require `VIEW_CHANNEL`, unattached files are uploader-only.
    - Downloads stream `application/octet-stream` with safe `Content-Disposition`, `private, no-store`, and `nosniff`.
  - Messages:
    - `attachment_ids` accepts up to 10 unique uploads by the same member in the same channel, unattached.
    - Files are linked in the message insert transaction; unavailable IDs roll back the message.
    - Message JSON hydrates `attachments` and `reactions`; empty content is allowed with attachments.
    - Nonce replay equality includes the attachment ID set; conflicting sets return `409 nonce_conflict`.
    - Message delete queues attachment files in `pending_file_deletions`; channel delete queues attached and unattached files.
  - Reactions:
    - `PUT`/`DELETE .../reactions/{emoji}/@me`, idempotent `204`.
    - Percent-decoded UTF-8, 1–64 code points, exact comparison, control characters rejected.
    - `Message.reactions` has per-emoji `count` and viewer-relative `me`.
    - `reaction.add`/`reaction.remove` carry the count after the change and are emitted only on actual changes through the channel audience.
  - Cleanup:
    - `attachments.CleanupWorker` drains due deletions every 30s with exponential backoff (cap 1h), prunes unattached uploads after 24h, and runs one pass at startup.
    - Wired into `serve` with explicit shutdown (`<-cleanupDone` after the listener stops).
  - Tests: storage limits/keys, service validation/dimensions/cleanup, worker drain/retry/prune, store attachments/reactions/queues, domain attachments/reactions, HTTP upload/download/message attachments/reactions/events.
  - Docs: new `docs/attachments.md`; updated messages/gateway/security/architecture/deployment/README/PLAN and this hand-off.
- **What is stubbed/broken:**
  - The pinned contract has **no thumbnail field**. N08 stores image width/height only; no thumbnails.
  - There is **no standalone reaction-list endpoint**. Reactions appear only in `Message.reactions`.
  - `Message.reactions[].me` is viewer-specific, but message events are broadcast. Events use the actor's view; reaction events carry `user_id` so clients correct their own `me`. This ambiguity is recorded.
  - No chunked/resumable uploads. The global transport limit is 26 MiB (25 MiB file + multipart overhead); JSON routes check `Content-Length` against 1 MiB, but a chunked JSON body could reach the transport limit.
  - Content types are allowlisted and images decoded, but non-image bytes are not deeply inspected; there is no antivirus or external moderation.
  - Attachment reuse across messages is not supported; no reference counting.
  - The upload rate limit and cleanup interval are process-local/hardcoded (30/min, 30s).
  - Deletion retries are unbounded; there is no dead-letter state or metrics.
  - User deletion has no endpoint; attachment files for that path would need queueing when it lands.
  - `member.update` on CLI role assignment remains unimplemented from N07.
  - Kick/ban/timeout and `member.remove` remain blocked by missing protocol endpoints.
  - `PATCH /users/@me` and `GET /users/{user_id}` remain unimplemented.
- **Next task:** materialize `plans/09-retention.md`, then start N09 task 1. N09 owns retention settings, `nest_stats.message_count`, async eviction, file cleanup integration, and disk reclamation.
- **Traps:**
  - Migration `0007_attachments_reactions` adds all three tables. `pending_file_deletions.storage_key` is unique; enqueue uses `ON CONFLICT DO NOTHING`.
  - Attachment storage keys are 24 random bytes base64url; never expose them. `Attachment.url` is built from the attachment ID.
  - `Storage.Save` writes to a temp file, enforces `maxBytes+1`, syncs, closes, renames, and chmods 0600. Do not stream directly to the final path.
  - `Storage.Open/Delete` validate `^[A-Za-z0-9_-]{16,128}$`; keep the G304/G302 suppressions with their justifications.
  - `Service.Upload` removes the stored file on image-decode or metadata-store failure. Keep cleanup paths.
  - Image dimensions use stdlib PNG/JPEG/GIF decoders. WebP/AVIF are not in the allowlist.
  - `sniffContentType` only replaces missing or `application/octet-stream`; it rewinds the multipart file with `Seek(0,0)`.
  - The upload route is not behind `requireJSON`. `requireJSON` checks `Content-Length` against 1 MiB; the global Fiber body limit is `attachments.MaxBytes + 1 MiB`.
  - `attachmentTooLarge` reports `max_bytes = attachments.MaxBytes`; the global 413 details also use that value.
  - Download uses `SendStreamWriter` and closes the file inside the writer. Do not `defer file.Close()` in the handler; the body is written after the handler returns.
  - `attachmentResponse` has `message_id`/`width`/`height` pointers so they serialize as null.
  - `store.CreateMessage` now takes `attachmentIDs` and attaches with `UPDATE ... WHERE message_id IS NULL AND uploader_id = ? AND channel_id = ?`; zero rows returns `ErrAttachmentUnavailable` and rolls back.
  - `hydrateMessages` loads attachments in batch. Mentions are ordered by `rowid` to preserve text order; do not switch back to user ID ordering.
  - `CreateMessage` fetches `MessageByID` after commit to hydrate author/mentions/attachments; domain then hydrates reactions.
  - `sameMessage` compares the attachment ID set; a nonce replay with a different set is `409 nonce_conflict`.
  - `DeleteMessage` selects attachment keys, deletes the message, enqueues keys, and commits in one transaction. `DeleteChannel` selects all channel attachments (attached and unattached) before deleting.
  - `PruneUnattachedAttachments` queues keys and deletes rows in one transaction; the worker calls it with `now - 24h`.
  - `DueFileDeletions` compares protocol timestamp strings; tests use a future `now` because message deletes queue with wall-clock `time.Now`.
  - Reaction target validation calls `GetMessage`, which hydrates reactions; it is extra work but verifies channel/message existence and visibility.
  - Reaction events are published only when `changed` is true. Counts are read inside the add/remove transaction.
  - Emoji path handling uses `url.PathUnescape` on Fiber's param; exact strings (including variation selectors) are distinct.
  - `messageJSON` builds `reactions` from store summaries; `me` is relative to the request principal/actor.
  - `messageResponse.Attachments` is `[]attachmentResponse`; keep empty arrays non-null.
  - The HTTP test env constructs attachment storage under `t.TempDir()` and wires `Attachments`; tests using uploads need it.
  - The cleanup worker is started in `serve`; wait for `cleanupDone` after the listener stops. Do not close the DB before the worker exits.
  - `attachments.CleanupWorker` has a 30s default interval; `DrainOnce`/`PruneOnce` are exposed for tests.
  - Upload/download tests use `multipart.Writer` and `SendStreamWriter`; do not replace with `SendFile` (storage keys have no extension).
- **Commands:**
  - `make check`, `go test -race ./...`, `make spec-check`
  - `make dev`, `make build`, `make test`, `make lint`
  - `./bin/nest invite create --expires 168h --max-uses 1`
  - `./bin/nest member roles <user_id>`
  - `./bin/nest member role add <user_id> <role_id>`
  - `curl -fsS localhost:8080/healthz`, `/readyz`, `/api/v1/nest`, `/.well-known/huginn`
  - Upload requires bearer auth and multipart: `curl -H "Authorization: Bearer $TOKEN" -F file=@photo.png .../attachments`
  - `docker build -t huginn-nest:dev .`
  - `HUGINN_PUBLISH_PORT=8080 docker compose up -d --build`
  - `git log --oneline` to inspect N01–N08 commits.
- **Open questions / protocol gaps:**
  - Thumbnails need a schema field and generation policy.
  - A standalone reaction list endpoint would help large reaction sets; the current contract only aggregates.
  - The `me` field in broadcast message events needs a protocol clarification.
  - Chunked/resumable uploads and per-nest storage quotas are future work.
  - Should uploads be scanned or type-verified more deeply? Current policy is allowlist + image decode.
  - Cleanup interval/retry policy and metrics should become configurable in N09/N13.
  - Attachment reuse/reference counting and object storage are out of scope for v1.
  - N09 must integrate retention eviction with the attachment deletion queue and `nest_stats`.
  - Read-state/unread, typing triggers, role mentions, and user profile endpoints remain missing.
  - Gateway sequence/resume persistence, trusted proxy config, and audit retention remain open.
  - Remaining earlier gaps: retention N09, voice N10, video N11, Lua N12, hardening N13.

## Current state

| Item | State |
|---|---|
| Git repository | initialized; N08 is pushed to `origin/main` |
| Go module | `github.com/huginn/huginn-nest` |
| Fiber app | working |
| SQLite schema | `0001_init` … `0007_attachments_reactions` |
| Protocol snapshot | `1.0.0-rc.1`, manifest verified |
| Meta endpoints | normative well-known, nest info, health, readiness |
| Auth | challenge/register/verify/refresh/logout, bearer, rate limits, audit, open/invite/closed registration |
| Owner + permissions | first user owner; default `@everyone` role; resolver, hierarchy, overwrites |
| Rooms and channels | CRUD, ordering, cursor pagination, default bootstrap, hidden-channel filtering |
| Gateway | `/gateway/v1`, HELLO/IDENTIFY/READY, heartbeat, resume, presence, message/member/role/reaction dispatches, channel audience filtering |
| Messages | CRUD, nonce idempotency, slowmode, embeds, mentions, attachments, reactions, before/after/around |
| Invites | hashed codes, expiry, uses, revocation, CLI operator commands, invite-only registration |
| Members | list/get/nickname update, role hydration, join-time ordering, gateway add/update |
| Roles | default role, CRUD, hierarchy, pagination, gateway create/update/delete, operator assignment |
| Attachments | 25 MiB uploads, opaque storage, authenticated download, message attachment IDs, cleanup worker |
| Reactions | add/remove, counts/me, exact emoji keys, `reaction.*` events |
| Audit | internal `audit_log`; no HTTP surface |
| Moderation | kick/ban/timeout surface blocked by protocol; `banned_until` enforced in auth |
| Nest identity key | `data/nest_ed25519.key`, 0600 |
| Auth signing key | `data/auth_ed25519.key`, 0600 |
| Docker image | working (non-root, health check) |
| CI | workflow present; N08 run `48258836682` passed on `main` |
| Completed chunks | N01–N08 |
| Next chunk file | `plans/09-retention.md` not materialized |

## Session log

### 2026-12-09 — N08 attachments and reactions
- Added migration `0007_attachments_reactions` with attachments, reactions, and the pending file-deletion queue.
- Added `internal/attachments` opaque storage, upload validation (filename/type/size/dimensions), and the retry/prune cleanup worker.
- Added multipart upload and authenticated streaming download, body-limit changes, and the upload rate limit.
- Added message `attachment_ids`, transactional linking, nonce-replay equality, hydration, and delete/channel-delete file queueing.
- Added reaction add/remove, exact emoji validation, message reaction summaries with `me`, and `reaction.add`/`reaction.remove` channel events.
- Added storage/service/worker/store/domain/HTTP tests and `docs/attachments.md`; updated messages/gateway/security/architecture/deployment/README/PLAN.
- Commits: `d864602` attachments schema/storage, `6eb2dc4` upload/download, `655541d` message attachments, `b12add7` reactions, `3fae7d1` docs/hand-off, plus this CI note. CI run `48258836682` passed.

### 2026-12-08 — N07 roles and permissions
- Added migration `0006_roles_permissions` with roles, the seeded `@everyone` role, member roles, channel overwrites, and `audit_log`.
- Added role store/domain CRUD, hierarchy, default-role protections, decimal-string permissions, and audit rows.
- Added the effective permission resolver, role caching/invalidation, authority, and channel-overwrite resolution.
- Added role REST routes and `role.create`/`role.update`/`role.delete` gateway events.
- Replaced the permission stub across rooms, channels, members, and messages; hidden channels now look absent and events are audience-filtered live and at replay.
- Added operator `nest member roles` and `nest member role add/remove` commands because the pinned contract has no assignment endpoint.
- Added store/domain/permissions/HTTP/gateway tests and `docs/roles.md`; updated messages/gateway/auth/architecture/security/deployment/README/PLAN docs.
- Kick/ban/timeout and `member.remove` remain blocked by missing protocol endpoints and are recorded gaps.
- Commits: `5c34f90` role schema/store, `79904d8` resolver, `d76da38` role API, `5552558` enforcement/audiences, `812bbf6` docs/hand-off, plus this CI note. CI run `48175237634` passed.

### 2026-12-08 — N06 invites and members
- Added migration `0005_invites_members` with hashed invite codes and member profile columns.
- Added `internal/invite` code generation/hashing and store create/list/revoke/atomic redemption.
- Added `nest invite create/list/revoke` operator commands; left HTTP invite CRUD out because the pinned contract has none.
- Added `auth.registration = "invite"` with `registration_closed`/`invalid_invite` semantics and transactional redemption.
- Added the member store projection, domain service, list/get/nickname REST routes, and permissions.
- Added `member.add`/`member.update` gateway dispatches and the self `member.add` after a fresh READY.
- Added store/domain/HTTP/auth/gateway tests, `docs/members.md`, and updated auth/architecture/gateway/security/deployment/README/PLAN docs.
- Commits: `372ccc1` invites, `daa9d37` invite gate, `a95fae2` members, `0179437` gateway member events, `837a15a` invite rate limit, `7785d76` docs/hand-off. CI run `48162794236` passed.

### 2026-12-08 — N05 text messaging
- Added migration `0004_messages` and message/mention store operations with channel-ordered pagination.
- Added message domain validation, nonce replay/conflict, slowmode, embeds, mention parsing, and author/manage edit-delete rules.
- Added message REST endpoints with channel-scoped cursors, attachment/reaction empty arrays, and a member message-send baseline.
- Added `message.create`, `message.update`, and `message.delete` gateway dispatches from committed mutations.
- Added message send rate limiting and `Retry-After` propagation for slowmode.
- Added store/domain/HTTP/gateway event tests, including a real Fiber + auth WebSocket event flow.
- Added `docs/messages.md` and updated gateway/security/architecture/README/PLAN docs.
- Commits: `c9a20b0` messages, `f4fa485` docs/hand-off, plus this CI-note commit.

### 2026-12-08 — N04 gateway
- Added the gateway config surface and validation, hub/session lifecycle, version negotiation, and close codes.
- Implemented HELLO, IDENTIFY, READY, heartbeats, live session checks, and graceful shutdown.
- Implemented per-user sequences, bounded replay buffers, single-use hashed resume tokens, replay, and presence.
- Added bounded outbound queues, write deadlines, backpressure closure, and per-source connection rate limiting.
- Wired the Fiber v3 WebSocket route and process shutdown order.
- Added gateway config, auth `CheckSession`, unit/integration tests, and a real Fiber + auth route test.
- Added `docs/gateway.md` and updated architecture, auth, security, deployment, README, and PLAN.
- Commits: `086d672` gateway implementation, `927acdb` heartbeat shutdown reap, `7c201f2` connection-limit fix.

### 2026-12-08 — N03 rooms and channels
- Added `0003_rooms_channels`, the single-owner flag, first-user ownership, and earliest-user promotion.
- Added the v1 permission bitfield, the N03 owner/member stub, and tests.
- Added Fiber-free room/channel domain services with validation and protocol errors.
- Added room/channel store methods, ordering, append positions, conflict-safe room deletion, and idempotent default bootstrap.
- Added owner-only room/channel HTTP endpoints, authenticated reads, cursor pagination, channel room filtering, and explicit null topic updates.
- Added store, domain, permission, and HTTP tests; updated `make check` and race verification.
- Verified the real binary: default `Welcome` room with `general`/`General`, owner CRUD, member `403`, and pagination.
- Commits: `edd7b4e` rooms/channels/owner/bootstrap, `8dd4133` docs/hand-off.

### 2026-12-08 — N02 identity and auth
- Vendored the complete `huginn-protocol` `1.0.0-rc.1` snapshot, recorded `SPEC_SOURCE`, changed `sync-spec` to copy the full snapshot, and added `make spec-check`.
- Replaced the provisional meta shapes with the normative well-known and `NestInfo` documents; fixed the error envelope, spec-version header, and request-ID validation.
- Added migration `0002_auth`, the auth store surface, dedicated auth signing key, and `[auth]`/`public_url` configuration.
- Implemented Ed25519 challenge, registration, and verification, plus EdDSA JWT access tokens and hashed rotating refresh tokens.
- Implemented refresh reuse detection, idempotent logout, bearer middleware, `GET /users/@me`, rate limits, and auth audit events.
- Added unit, store, HTTP, and race tests, then verified the flow against a running binary.
- Added `docs/auth.md` and updated architecture, security, deployment, README, and PLAN.
- Commits: `75f069c` protocol adoption, `17032f2` auth schema/store/config, `70e2788` challenge/register/verify, `c68751f` refresh/logout/middleware, `9e5e52a` docs/hand-off.

### 2026-12-08 — N01 foundation
- Bootstrapped the Go module, Fiber app, config, slog logging, request IDs, recovery, and graceful shutdown.
- Added the SQLite store with WAL, busy timeout, foreign keys, incremental auto-vacuum, embedded migrations, and `nest_meta`/`nest_stats`.
- Added the persisted nest ULID identity and Ed25519 keypair.
- Added health, readiness, nest info, and well-known endpoints with tests.
- Added the non-root Dockerfile, compose stack, env example, and deployment notes.
- Added Makefile, golangci-lint config, CI, README, architecture/security docs, ADR-0001, spec placeholder, and AGPL license.
- Verified `make check`, Docker image build, container run with a persistent volume, and compose health.
- Commits: `375fae0` docs, `dd5a07a` bootstrap, `5195563` store/migrations, `c53053e` endpoints, `8993c7f` packaging, `cf2426c` tooling/CI/docs, `9eec80a` license headers.

### 2026-12-08 — bootstrap docs
- Wrote `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, and `plans/01-foundation.md`.
- No code, tests, or commits.

### 2026-12-08 — license headers
- Removed the AGPL "How to Apply" appendix from `LICENSE`; the file now carries the project notice and the AGPL terms only.
- Added the AGPL-3.0-or-later header to every Go, SQL, shell, Makefile, and Dockerfile source file. The change to `migrations/0001_init.sql` is comment-only; the migration body is unchanged.
- Documented the header requirement in `AGENTS.md` and added it to the definition of done.
- Verified `make check` is green after the change.
