# Permissions

Status: draft, v1. Normative for role permissions and every REST or gateway
operation that checks them. The wire encoding is the decimal-string bitfield in
`../schemas/nest/permission-bitfield.yaml`.

Permission checks are server-side. Clients may use the same rules to hide or
disable controls, but a client-side check is never authorization.

## 1. Encoding

A permission set is an unsigned 64-bit integer encoded as a decimal string:

```text
"1106"
```

Clients MUST preserve unknown bits when reading, writing, or copying a
permission value. Servers MUST ignore unknown bits they do not implement and
MUST NOT reject a value solely because an unknown bit is set. Bit assignments
are additive in v1.

Bit `n` has value `1 << n`.

## 2. Bits

| Bit | Name | Decimal | Hex | Applies to |
|---|---|---|---|---|
| 0 | `VIEW_CHANNEL` | 1 | `0x1` | Channels and their messages |
| 1 | `SEND_MESSAGES` | 2 | `0x2` | Text channels |
| 2 | `MANAGE_MESSAGES` | 4 | `0x4` | Any message in the nest |
| 3 | `MANAGE_CHANNELS` | 8 | `0x8` | Rooms and channels |
| 4 | `MANAGE_ROLES` | 16 | `0x10` | Roles and member nicknames |
| 5 | `KICK_MEMBERS` | 32 | `0x20` | Membership removal |
| 6 | `BAN_MEMBERS` | 64 | `0x40` | Bans |
| 7 | `CONNECT` | 128 | `0x80` | Voice/video channels |
| 8 | `SPEAK` | 256 | `0x100` | Voice channels |
| 9 | `STREAM` | 512 | `0x200` | Video and screen share |
| 10 | `MENTION_EVERYONE` | 1024 | `0x400` | `@everyone` and role mentions |
| 11 | `ADMINISTRATOR` | 2048 | `0x800` | All permissions, except owner-only operations |
| 12 | `MUTE_MEMBERS` | 4096 | `0x1000` | Server-mute voice participants |
| 13 | `DEAFEN_MEMBERS` | 8192 | `0x2000` | Server-deafen voice participants |

Future bits are assigned in ascending order in a minor spec release.

`MUTE_MEMBERS` and `DEAFEN_MEMBERS` are additive to the v1 bitfield. They apply
only to voice participants and do not remove a member from a voice channel.
`ADMINISTRATOR` grants both. The owner and `ADMINISTRATOR` bypass the role
hierarchy when using them.

## 3. Resolution

Effective permissions for a member in a channel are resolved in this order:

1. The nest owner has every permission and bypasses channel overwrites.
2. Start with the permissions of the default `@everyone` role.
3. OR in the permissions of every assigned role. Role permissions are additive,
   not "highest role wins".
4. If `ADMINISTRATOR` is present, grant every permission and skip channel
   overwrites.
5. Apply channel overwrites. A member-specific overwrite takes precedence over
   role overwrites. Within the same tier, deny wins over allow. Across tiers,
   the member overwrite wins even when a role allows.
6. A permission that was never granted is denied.

`VIEW_CHANNEL` is required to read a channel, its messages, its attachments, or
its presence. Hiding a channel MUST also hide its messages and events; servers
MUST filter list responses rather than return a hidden channel with an error.

The default `@everyone` role always exists. It cannot be deleted and its
permissions are the nest-wide baseline.

## 4. Role hierarchy

- Roles are ordered by `position`; higher positions are more senior.
- A member MUST NOT create, update, delete, or assign a role whose position is
  at or above their own highest role, unless they are the owner or hold
  `ADMINISTRATOR`.
- The owner's highest role is above every role.
- Deleting a role removes it from members atomically.

## 5. Endpoint requirements

| Operation | Requirement |
|---|---|
| `GET /api/v1/users/@me`, `PATCH /api/v1/users/@me` | Authenticated; self only |
| `GET /api/v1/users/{user_id}` | Authenticated nest member |
| `GET /api/v1/nest/roles`, `GET /api/v1/nest/roles/{role_id}` | Authenticated nest member |
| `POST/PATCH/DELETE /api/v1/nest/roles...` | `MANAGE_ROLES` and role hierarchy |
| `GET /api/v1/nest/members`, `GET /api/v1/nest/members/{user_id}` | Authenticated nest member |
| `PATCH /api/v1/nest/members/{user_id}` | Self nickname, or `MANAGE_ROLES` for another member |
| `PATCH /api/v1/nest` | Owner |
| `GET/PATCH /api/v1/nest/retention` | Owner |
| `GET /api/v1/nest/rooms`, `GET /api/v1/nest/rooms/{room_id}`, `GET /api/v1/nest/channels`, `GET /api/v1/nest/channels/{channel_id}` | Authenticated nest member; hidden channels return `404` |
| `POST/PATCH/DELETE /api/v1/nest/rooms...`, `.../channels...` | `MANAGE_CHANNELS` |
| `GET /api/v1/channels/{channel_id}/messages` | `VIEW_CHANNEL` |
| `POST /api/v1/channels/{channel_id}/messages` | `VIEW_CHANNEL` and `SEND_MESSAGES` |
| `PATCH/DELETE` own message | Author, plus `VIEW_CHANNEL` |
| `PATCH/DELETE` another message | `MANAGE_MESSAGES` |
| Reactions and attachment upload | `VIEW_CHANNEL` and `SEND_MESSAGES` |
| `GET /api/v1/channels/{channel_id}/voice` | `VIEW_CHANNEL` |
| `POST /api/v1/channels/{channel_id}/voice` | `VIEW_CHANNEL` and `CONNECT`; `SPEAK` to publish audio; `STREAM` for `self_video` or `self_stream` |
| `PATCH /api/v1/channels/{channel_id}/voice` | Active session; `STREAM` to enable video or screen share |
| `DELETE /api/v1/channels/{channel_id}/voice` | Idempotent leave after the visibility check |
| `PATCH /api/v1/channels/{channel_id}/voice/{user_id}` | `MUTE_MEMBERS` for `server_mute`; `DEAFEN_MEMBERS` for `server_deaf`; role hierarchy |

`MENTION_EVERYONE` is required to use `@everyone` or to mention a role that is
not `mentionable`. A role marked `mentionable` may be mentioned by any member
who can send messages in the channel.

## 6. Failure behavior

- A missing or unusable token returns `401 unauthorized`.
- An authenticated member without the required permission receives
  `403 forbidden`.
- A resource the member cannot view returns `404 not_found`, so hidden
  channels, messages, and members do not leak their existence.
- Permission changes take effect on the next request. Live gateway sessions
  must stop delivering events for permissions they no longer hold.
