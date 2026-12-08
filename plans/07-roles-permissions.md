# N07 — Roles, permissions, moderation

Status: complete for the normative scope (kick/ban/timeout blocked by protocol gaps)
Goal: add role CRUD, the default `@everyone` role, real permission resolution
(owner, roles, administrator, channel overwrites, hierarchy), enforce it across
REST and the gateway, filter channel-scoped events by audience, and lay the
internal audit/assignment foundation for moderation.
Prerequisites: N06 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/docs/permissions.md`, the Roles operations in
`spec/openapi/nest.v1.yaml`, `spec/schemas/nest/role*.yaml`,
`spec/schemas/nest/member.yaml`, and `spec/docs/events.md` sections 10–11.

## Protocol gaps recorded before coding

- The pinned contract has **no role-assignment endpoint**. `Member.roles` is
  read-only and `MemberUpdateRequest` only carries `nickname`. N07 adds the
  `member_roles` table, resolver support, and local `nest member role`
  commands. CLI assignments do not emit `member.update` because they happen in
  a separate process; clients refetch members or reconnect. A future protocol
  endpoint can publish the event in-process.
- There is **no channel-overwrite schema or endpoint**. N07 stores and resolves
  overwrites (role and member tiers, deny wins, member tier last) so the
  resolver is complete and testable, but no HTTP surface is invented.
- There are **no kick, ban, or timeout endpoints** and no defined
  `member.remove`/timeout semantics on the member list. N07 does not invent
  them. `users.banned_until` remains enforced by auth; `users.timeout_until`
  stays display-only. Moderation waits for a protocol revision.
- There is **no audit-log HTTP surface**. N07 adds the `audit_log` table and
  records role create/update/delete and CLI role assignment; no endpoint is
  invented.
- Role colors and permissions accept unknown/high bits. Permissions are stored
  as decimal text so the full unsigned 64-bit range survives SQLite's signed
  integers.

## Tasks (5 max)

- [x] **Task 1 — Role schema, default role, and store primitives.**
  - Migration `0006_roles_permissions`: `roles` (with one default), `member_roles`, `channel_role_overwrites`, `channel_member_overwrites`, and `audit_log`.
  - Seed `@everyone` at position 0 with the current `VIEW_CHANNEL | SEND_MESSAGES` baseline; protect it with a single-default index.
  - Store: role CRUD/order, `ListAllRoles`, member role IDs and assignment, channel overwrites, audit insert/list, and `ListAllChannels`.
  - Populate `Member.roles` from assignments in list/get.
  - Tests: default seed/protection, CRUD and ordering, assignment cascade, overwrite read/write, audit rows, member roles.

- [x] **Task 2 — Permission resolver and hierarchy.**
  - Replace the `ForUser` stub with a resolver: owner, default role, additive assigned roles, `ADMINISTRATOR`, channel overwrites (role tier then member tier, deny wins), and `VIEW_CHANNEL`.
  - Cache the role list with explicit invalidation; read assignments per request so CLI changes apply immediately.
  - Add `Authority` (owner/administrator/highest position) and `ViewableChannels`.
  - Tests: the full matrix, administrator bypass, overwrite precedence, cache invalidation, role hierarchy authority.

- [x] **Task 3 — Role REST API and gateway events.**
  - `GET/POST /api/v1/nest/roles` and `GET/PATCH/DELETE /api/v1/nest/roles/{role_id}` with decimal-string permissions, color/name/position validation, and desc-position pagination.
  - `MANAGE_ROLES` plus hierarchy checks; default role cannot be renamed, moved, or deleted (`409 conflict`).
  - Publish `role.create`/`role.update` with the full `Role` and `role.delete` with `{role_id}` after commit; invalidate the resolver.
  - Tests: CRUD, permissions, hierarchy, default conflicts, pagination, event payloads, audit rows.

- [x] **Task 4 — Enforcement, channel audience, and operator assignment.**
  - Replace every `permissions.ForUser` check with resolver snapshots in room/channel/member/message handlers.
  - Filter hidden channels from list responses and return `404` for hidden get/message routes; enforce `SEND_MESSAGES`, `MANAGE_MESSAGES`, and `MENTION_EVERYONE` per channel.
  - Add channel-scoped gateway publishing: live delivery checks the audience and replay re-checks the resuming user's current `VIEW_CHANNEL` set.
  - Add `nest member roles <user_id>`, `nest member role add|remove <user_id> <role_id>` with audit rows.
  - Tests: hidden channel visibility, per-channel send/manage/mention, live event filtering, replay filtering, CLI/store assignment.

- [x] **Task 5 — Docs, verification, and hand-off.**
  - Add `docs/roles.md`; update permissions/auth/gateway/security/deployment/README/PLAN/PROGRESS and examples.
  - Run `make check`, `go test -race ./...`, `make spec-check`, `git diff --check`, Docker build/start, and a real-binary smoke test covering role CRUD, assignment, visibility, and audience filtering.
  - Stop at the N07 boundary.

## Acceptance criteria

- `@everyone` exists in every nest, lists as `is_default: true`, and cannot be renamed, moved, or deleted.
- Role JSON matches the pinned schema, including decimal-string permissions and null color.
- Role CRUD requires `MANAGE_ROLES` and enforces the position hierarchy unless the actor is the owner or holds `ADMINISTRATOR`.
- Effective permissions OR the default and assigned roles, apply `ADMINISTRATOR`, then channel overwrites; hidden channels look absent.
- Message sends require channel `VIEW_CHANNEL` + `SEND_MESSAGES`; edits/deletes require `MANAGE_MESSAGES` for non-authors.
- Channel-scoped gateway events are not delivered live or replayed to members without `VIEW_CHANNEL`.
- Role gateway events carry the exact REST representation and are published only after commit.
- Role create/update/delete and CLI assignments leave audit rows.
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

Results on 2026-12-08:

- `make check`: green (vet, golangci-lint 0 issues, tests, build).
- `go test -race ./...`: green.
- `make spec-check`: contract check passed, manifest verified.
- `git diff --check`: clean.
- Docker image built; container readiness and Docker health became `healthy`.
- Real-binary smoke test: owner/member registration → role create → CLI `nest member role add` → member list shows the role → `role.create`/`role.update`/`role.delete` gateway events → member role creation below the hierarchy allowed, at the hierarchy `403` → default role `VIEW_CHANNEL` removed → hidden channel get/list/messages all invisible to the member, owner message event not delivered → default view restored → CLI `nest member role remove` → audit rows for create/update/delete/assign/unassign.

## Stop rule

Do not start N08. Update `docs/PROGRESS.md` with a complete hand-off and stop.
