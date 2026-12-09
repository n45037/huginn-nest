# Roles and permissions — Huginn Nest

Status: N07 implementation, pinned to `huginn-protocol` `1.0.0-rc.2`.
Normative sources: `spec/docs/permissions.md`, the Roles operations in
`spec/openapi/nest.v1.yaml`, `spec/schemas/nest/role*.yaml`,
`spec/schemas/nest/member.yaml`, and `spec/docs/events.md` sections 10–11.

## Role model

Every nest has a default `@everyone` role. It is seeded by migration
`0006_roles_permissions` at position `0` with the baseline
`VIEW_CHANNEL | SEND_MESSAGES` (`"3"`). It is implicit for every member, cannot
be assigned in `member_roles`, and cannot be renamed, moved, or deleted.

Other roles are created through the API. Roles are ordered by descending
`position`; higher positions are more senior. Roles are additive: a member's
base permissions are the default role OR every assigned role.

```json
{
  "id": "role_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "name": "@everyone",
  "color": null,
  "permissions": "3",
  "position": 0,
  "hoist": false,
  "mentionable": false,
  "is_default": true,
  "created_at": "2026-12-08T12:00:00.000Z"
}
```

- `permissions` is an unsigned 64-bit bitfield encoded as a decimal string.
  Unknown/high bits are preserved. Values are stored as text so the full range
  survives SQLite's signed integers.
- `color` is `#RRGGBB` or null; the server normalizes it to lowercase.
- `name` is trimmed and 1–100 characters.
- `position` is 0–1000.
- Custom roles cannot set `is_default`.

## Endpoints

| Method | Path | Requirement |
|---|---|---|
| GET | `/api/v1/nest/roles` | Authenticated member |
| POST | `/api/v1/nest/roles` | `MANAGE_ROLES` + hierarchy |
| GET | `/api/v1/nest/roles/{role_id}` | Authenticated member |
| PATCH | `/api/v1/nest/roles/{role_id}` | `MANAGE_ROLES` + hierarchy |
| DELETE | `/api/v1/nest/roles/{role_id}` | `MANAGE_ROLES` + hierarchy |

The list uses the shared `limit` (1–100, default 50) and opaque cursor. It is
ordered by descending position, then role ID.

Creating or updating a role requires `MANAGE_ROLES`. Unless the actor is the
owner or holds `ADMINISTRATOR`, the target role position and any new position
must be strictly below the actor's highest role position. Creating at or above
that position, editing/deleting a role at or above it, or moving a role to it
returns `403 forbidden`.

The default role may have its `permissions`, `color`, `hoist`, and `mentionable`
updated by an authorized actor. Renaming it, moving it, or deleting it returns
`409 conflict`.

## Resolution

Effective permissions for a member in a channel:

1. The nest owner has every permission and bypasses channel overwrites.
2. Start with the default role permissions.
3. OR in every assigned role's permissions.
4. If `ADMINISTRATOR` is present, grant every permission and skip overwrites.
5. Apply channel role overwrites for the default and assigned roles:
   `(permissions | allow) &^ deny`.
6. Apply the member-specific overwrite last:
   `(permissions | allow) &^ deny`.
7. Anything never granted is denied.

`VIEW_CHANNEL` is required to read a channel, its messages, or its events. A
hidden channel returns `404 not_found`, and list responses omit it entirely.

`SEND_MESSAGES` is required to post. `MANAGE_MESSAGES` lets a member edit or
delete another member's message. `MENTION_EVERYONE` gates `@everyone`.
`MANAGE_CHANNELS` gates room/channel CRUD. `MANAGE_ROLES` gates role CRUD and
editing another member's nickname.

The resolver caches the global role list until a role mutation invalidates it.
Member assignments and channel overwrites are read per request, so operator CLI
assignments take effect on the next request.

## Channel overwrites

The resolver supports role and member overwrites with the precedence above.
The pinned `1.0.0-rc.2` contract has **no overwrite schema or endpoint**, so N07
stores and tests them but does not expose an HTTP surface. They are written by
store methods for a future protocol chunk.

## Gateway behavior

- `role.create` and `role.update` carry the full REST `Role` after commit.
- `role.delete` carries `{role_id}` after commit.
- Member role IDs are included in `GET /api/v1/nest/members...` and in the
  gateway `Member` object.
- Channel-scoped `message.create`, `message.update`, and `message.delete` are
  delivered only to user streams that currently hold `VIEW_CHANNEL`.
- Resume replay re-checks the resuming member's current viewable-channel set, so
  a member who lost access does not receive buffered hidden-channel events.
- Role events are nest-scoped; they do not contain secrets.

## Operator role assignment

The pinned contract has no role-assignment endpoint. `Member.roles` is
read-only and `MemberUpdateRequest` only carries `nickname`. N07 therefore adds
local operator commands:

```bash
nest member roles <user_id>
nest member role add <user_id> <role_id>
nest member role remove <user_id> <role_id>
```

Assignments are committed to `member_roles` and audited. Because the command
runs in a separate process, it **does not emit `member.update`** to a running
gateway; clients pick up the new roles on the next member fetch or reconnect. A
future protocol endpoint can publish the in-process event and reuse the same
store/resolver.

## Audit log

`audit_log` records role create/update/delete and CLI role assignment with the
actor (null for CLI actions), action, target role, metadata JSON, and timestamp.
There is no audit HTTP surface in the pinned contract.

## Moderation gaps

The pinned contract has no kick, ban, or timeout endpoint, and no defined
`member.remove` or timeout behavior for the member list. N07 does **not** invent
them:

- `users.banned_until` remains enforced by authentication for bans set
  out-of-band, but there is no operator or HTTP surface.
- `users.timeout_until` is stored and rendered but has no enforcement semantics.
- `member.remove` is never emitted; N07 has no trigger.
- `PATCH /api/v1/users/@me` profile updates and `GET /api/v1/users/{user_id}`
  are still later work.

## Data model

Migration `0006_roles_permissions` adds:

- `roles`: ID, name, optional color, decimal permissions, position, hoist,
  mentionable, default flag, timestamps.
- `member_roles`: user/role pairs with cascade on either side.
- `channel_role_overwrites` and `channel_member_overwrites`: per-channel
  allow/deny bitfields with cascade on channel, role, or user deletion.
- `audit_log`: internal administrative history.

## Out of scope

- Role assignment over HTTP.
- Channel overwrite management over HTTP.
- Kick/ban/timeout endpoints and `member.remove`.
- Audit-log read endpoints.
- Per-role mentionability beyond the stored flag and `MENTION_EVERYONE` check.
