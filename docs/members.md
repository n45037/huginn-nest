# Members and invites — Huginn Nest

Status: N06 implementation, pinned to `huginn-protocol` `1.0.0-rc.2`.
Normative sources: the Members operations in `spec/openapi/nest.v1.yaml`,
`spec/schemas/nest/member*.yaml`, the `member.*` event schemas,
`spec/docs/conventions.md` section 7.4, `spec/docs/events.md` section 10, and
`spec/docs/permissions.md`.

## What this chunk implements

- Invite codes with an expiry, a maximum number of uses, and revocation.
- Invite-only registration (`auth.registration = "invite"`).
- `GET /api/v1/nest/members`, `GET /api/v1/nest/members/{user_id}`, and
  `PATCH /api/v1/nest/members/{user_id}`.
- `member.add` and `member.update` gateway dispatches.

## Invites

### Protocol gap

The pinned `1.0.0-rc.2` contract has **no invite management REST surface**.
The only normative invite behavior is the `invite_code` field on
`POST /api/v1/auth/register` and the `registration_closed` / `invalid_invite`
errors. The nest therefore does not invent HTTP endpoints for invite CRUD.
Invites are managed with local operator commands:

```bash
nest invite create --expires 168h --max-uses 1
nest invite list
nest invite revoke inv_01ARZ3NDEKTSV4RRFFQ69G5FAV
```

`nest invite create` prints the code once to stdout and stores only its
SHA-256 hash. The code cannot be recovered later; revoke it and create a new one
if it is lost. Commands use the same `HUGINN_CONFIG` and data directory as
`nest serve`, and run migrations before touching the database. Run them as the
same operating-system user that owns the data directory.

If the protocol later defines invite endpoints, they can call the same store
methods without a schema change.

### Code format and storage

- 24 random bytes encoded as unpadded base64url (32 characters).
- Only `SHA-256(code)` is stored in `invites.code_hash`.
- `max_uses = 0` means unlimited; the default is `1`.
- `--expires 0` means never expires; the default is 168 hours.
- `revoked_at` is set once; repeated revocation is idempotent.
- Codes are never written to logs, audit rows, or error details.

### Registration modes

```toml
[auth]
registration = "open"     # anyone with a key may register; invite_code ignored
# registration = "invite" # a valid, active invite code is required
# registration = "closed" # no new accounts, even with an invite
```

`HUGINN_AUTH_REGISTRATION` overrides the TOML value.

In `invite` mode:

- A missing or blank `invite_code` returns `403 registration_closed` with
  `details.invite_required = true`.
- An unknown, expired, exhausted, or revoked code returns
  `403 invalid_invite`.
- The invite is consumed in the same SQLite transaction as the challenge
  consumption and account insert. Any failure rolls everything back; a failed
  registration never consumes an invite.
- A fresh invite-only nest has no implicit first-user exemption. Create the
  first invite with `nest invite create` before registering the owner.

In `open` mode, `invite_code` is parsed but ignored. In `closed` mode every
registration returns `403 registration_closed`.

## Member REST API

All routes require a bearer access token.

| Method | Path | Result |
|---|---|---|
| GET | `/api/v1/nest/members` | Paged list ordered by join time |
| GET | `/api/v1/nest/members/{user_id}` | One member |
| PATCH | `/api/v1/nest/members/{user_id}` | Update a nickname |

The list uses the shared `limit` (1–100, default 50) and opaque `cursor`
parameters. A cursor is valid only for the members list. `page.next` moves
forward, `page.prev` moves back, and `page.has_more` reports either direction.

A member is rendered exactly as the pinned schema:

```json
{
  "user": {
    "id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
    "display_name": "Ada",
    "avatar_url": null,
    "created_at": "2026-12-08T12:00:00.000Z"
  },
  "nickname": null,
  "joined_at": "2026-12-08T12:00:00.000Z",
  "roles": [],
  "timeout_until": null,
  "is_owner": true
}
```

- `joined_at` is the account's `created_at`.
- `roles` lists assigned role IDs from `member_roles`. The implicit default
  `@everyone` role is not included. Assignments are managed with the operator
  commands described in `docs/roles.md` because the pinned contract has no
  assignment endpoint.
- `timeout_until` is stored and displayed, but the pinned contract defines no
  timeout endpoint or enforcement, so it remains null unless set out of band.
- `user` never contains a public key or private key material.

### Nickname rules

- A member may change their own nickname.
- Changing another member's nickname requires `MANAGE_ROLES`, resolved from the
  default role, assigned roles, and channel overwrites.
- `nickname` is trimmed and must be 1–64 characters.
- An explicit `null` clears the nickname.
- An omitted `nickname` is `400 invalid_request`; unknown body fields are
  ignored, as the protocol requires.

## Gateway events

### `member.add`

Sent when an account is created, with the same `Member` object as REST:

```json
{
  "op": "DISPATCH",
  "seq": 7,
  "d": { "event": "member.add", "data": { "...Member..." } }
}
```

The event is nest-scoped. A user who registers before opening a gateway
connection has no stream yet, so the event is not buffered for them. Instead,
every non-resumed `READY` for a user is followed by that user's own
`member.add`, as `spec/docs/events.md` requires. Resumed sessions do not emit a
fresh self event; the original may still be replayed from the resume buffer.

### `member.update`

Sent after a committed nickname change, with the full replacement `Member`. The
event schema also covers role, timeout, and profile changes, but the pinned
contract has no REST trigger for them. CLI role assignment does not emit this
event; clients refetch members or reconnect.

### `member.remove`

The dispatch schema exists, but there is no leave, kick, ban, timeout, or
self-remove endpoint in the pinned contract. No `member.remove` is emitted
today; a future protocol moderation surface owns the first trigger.

## Data model

Migration `0005_invites_members` adds:

- `invites`: `id`, `code_hash`, nullable `created_by`, `created_at`,
  nullable `expires_at`, `max_uses`, `uses`, and nullable `revoked_at`.
- `users.nickname`: nullable, 1–64 trimmed characters.
- `users.timeout_until`: nullable, reserved for moderation.

Migration `0006_roles_permissions` adds roles, `member_roles`, channel
overwrites, and the internal audit log; see `docs/roles.md`.

## Out of scope

- Invite management over HTTP (not in the pinned contract).
- Join/leave/kick/ban/timeout endpoints (not in the pinned contract).
- Role assignment over HTTP; N07 exposes operator commands only.
- Channel overwrite management over HTTP.
- Invite analytics, multi-use audit history, or per-role invites.
