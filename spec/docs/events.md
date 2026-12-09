# Gateway events

Status: draft, gateway v1. This document is the canonical catalog of
`DISPATCH` event types. Schemas define the bytes; this document defines
sequencing, authorization, fan-out, and the meaning of each event.

The envelope schema is
[`../schemas/gateway/dispatch.yaml`](../schemas/gateway/dispatch.yaml).
Lifecycle, heartbeat, resume, and close-code rules live in
[`gateway.md`](gateway.md). Shared REST conventions live in
[`conventions.md`](conventions.md).

All IDs, tokens, and hostnames in examples are test-only values.

## 1. Envelope and sequencing

Every event is one `DISPATCH` message:

```json
{
  "op": "DISPATCH",
  "seq": 42,
  "d": {
    "event": "message.create",
    "data": {}
  }
}
```

- `seq` starts at `1` for a fresh user stream and increases by exactly one for
  every event delivered to that user. It is scoped to one user in one nest and
  never resets or is reused on the same stream.
- `READY` is not a dispatch and does not consume a sequence number.
  Heartbeats are not dispatches and do not consume sequence numbers.
- The same mutation may produce different sequence numbers for different users,
  because each user's stream only contains events they are authorized to see.
- `d.event` is a namespaced event name. `d.data` is the payload defined by that
  event.
- Clients MUST process events in `seq` order, MUST ignore duplicate sequence
  numbers, and MUST ignore an unknown event type while still advancing their
  processed sequence.
- A gap means the client missed events. It MUST reconnect with its resume token
  or refetch through REST; it MUST NOT apply later events blindly.

## 2. Naming and forward compatibility

Event names match:

```text
^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$
```

The first segment is the resource family and the last segment is the action,
for example `message.create`, `reaction.remove`, or `messages.pruned`.
Uppercase labels from planning documents such as `MESSAGES_PRUNED` are
descriptive names, not wire values.

v1 is additive-only:

- A new event type MAY appear at any time. Clients ignore it but advance their
  sequence.
- New optional fields MAY appear in any event payload. Clients ignore unknown
  fields.
- Removing or renaming an event type, or making an optional field required, is
  a v2 change.
- Enums in event payloads are open unless the schema explicitly lists values.
  Clients preserve unknown values and treat them as an unknown state.

## 3. Delivery and authorization

- The gateway MUST authorize every event at enqueue time and again before
  replay. A member who cannot view the resource MUST NOT receive the event,
  even from the resume buffer.
- Channel-scoped events require `VIEW_CHANNEL` on the channel at delivery time.
  Message, reaction, typing, retention-prune, channel, and voice events are
  channel-scoped.
- Nest-scoped events go to every authenticated member. Room, member, role, and
  presence events are nest-scoped.
- When a permission or visibility change removes access to queued events, the
  gateway drops them. It MUST NOT renumber later events; the resulting gap makes
  the client resume or refetch, which is correct.
- Events MUST NOT contain access tokens, refresh tokens, resume tokens, public
  or private keys, attachment storage keys, or other secrets.
- Delivery is at-least-once across reconnect and replay. Duplicates are normal;
  clients dedupe by `seq` and apply idempotent payload handling.
- The mutating client usually receives its own event. Clients MUST tolerate
  self-events and use the authoritative payload instead of assuming the local
  optimistic copy won.

## 4. Ordering and atomicity

- Events that affect the same resource MUST be delivered in causal order in one
  user's stream. Sequence order is the only ordering guarantee clients need.
- A REST mutation that succeeds has already committed before its event is
  queued. A client that sees the REST response before the event may see the
  event arrive late; it MUST treat the event payload as authoritative.
- A single mutation MAY produce more than one event. For example, deleting a
  room also removes its channels, so the gateway MAY emit `room.delete` alone
  and expect clients to remove the room's channels locally, or emit
  `channel.delete` events before `room.delete`. The schema and section for each
  event defines which is required.
- An event that references another entity does not imply that the other entity
  is present in the client's cache. Clients refetch missing state through REST.

## 5. Ephemeral events

Typing, presence, and voice-speaking events describe state that expires quickly.
They still consume sequence numbers and are replayable like any other event, so
the client must check their timestamps or flags rather than assuming freshness.

- `typing.start` expires at `expires_at`. A replay after expiry is ignored.
- `presence.update` is authoritative when received. A later event for the same
  user replaces it. Presence is aggregated per user across that user's devices:
  no connected device is `offline`; any device in `dnd` makes the user `dnd`;
  otherwise any device in `idle` makes the user `idle`; otherwise the user is
  `online`.
- `voice.speaking` is a transition, not a lasting membership record. The
  `voice.state` event is the lasting record.
- v1 does not define `voice.state.connected_at` or `session_started_at`.
  Clients use the event receipt time for UI ordering; a future additive field
  can carry an authoritative timestamp.
- Servers SHOULD rate-limit ephemeral events so they cannot crowd out durable
  events in the resume buffer.

## 6. Event catalog

| Event | Data | Audience | Summary |
|---|---|---|---|
| `message.create` | `Message` | channel viewers | A new message was committed |
| `message.update` | `Message` | channel viewers | A message was edited or its embeds changed |
| `message.delete` | `{channel_id, message_id}` | channel viewers | A message was deleted |
| `reaction.add` | `{channel_id, message_id, user_id, emoji, count}` | channel viewers | A member added a reaction |
| `reaction.remove` | `{channel_id, message_id, user_id, emoji, count}` | channel viewers | A member removed a reaction |
| `typing.start` | `{channel_id, user_id, expires_at}` | channel viewers | A member is typing |
| `messages.pruned` | `{channel_id, before_message_id, deleted_count}` | channel viewers | Retention removed old messages |
| `room.create` | `Room` | all members | A room was created |
| `room.update` | `Room` | all members | A room was renamed or reordered |
| `room.delete` | `{room_id}` | all members | A room and its channels were deleted |
| `channel.create` | `Channel` | channel viewers | A channel was created |
| `channel.update` | `Channel` | channel viewers | A channel was renamed, reordered, or retyped |
| `channel.delete` | `{channel_id, room_id}` | channel viewers | A channel was deleted |
| `member.add` | `Member` | all members | A member joined the nest |
| `member.update` | `Member` | all members | A member's nickname, roles, timeout, or profile changed |
| `member.remove` | `{user_id}` | all members | A member left or was removed |
| `role.create` | `Role` | all members | A role was created |
| `role.update` | `Role` | all members | A role was changed |
| `role.delete` | `{role_id}` | all members | A role was deleted |
| `presence.update` | `{user_id, status}` | all members | A member's presence changed |
| `voice.state` | `VoiceState` | channel viewers | A member joined, left, or changed voice state |
| `voice.speaking` | `{channel_id, user_id, speaking}` | channel viewers | A member started or stopped speaking |

The data column names the payload shape. Exact limits and patterns are in the
schema for each event. Sections below define behavior the schema cannot express.

### 6.1 Schema map

| Event | Schema |
|---|---|
| `message.create` | [`message-create.yaml`](../schemas/gateway/events/message-create.yaml) |
| `message.update` | [`message-update.yaml`](../schemas/gateway/events/message-update.yaml) |
| `message.delete` | [`message-delete.yaml`](../schemas/gateway/events/message-delete.yaml) |
| `reaction.add` | [`reaction-add.yaml`](../schemas/gateway/events/reaction-add.yaml) |
| `reaction.remove` | [`reaction-remove.yaml`](../schemas/gateway/events/reaction-remove.yaml) |
| `typing.start` | [`typing-start.yaml`](../schemas/gateway/events/typing-start.yaml) |
| `messages.pruned` | [`messages-pruned.yaml`](../schemas/gateway/events/messages-pruned.yaml) |
| `room.create` | [`room-create.yaml`](../schemas/gateway/events/room-create.yaml) |
| `room.update` | [`room-update.yaml`](../schemas/gateway/events/room-update.yaml) |
| `room.delete` | [`room-delete.yaml`](../schemas/gateway/events/room-delete.yaml) |
| `channel.create` | [`channel-create.yaml`](../schemas/gateway/events/channel-create.yaml) |
| `channel.update` | [`channel-update.yaml`](../schemas/gateway/events/channel-update.yaml) |
| `channel.delete` | [`channel-delete.yaml`](../schemas/gateway/events/channel-delete.yaml) |
| `member.add` | [`member-add.yaml`](../schemas/gateway/events/member-add.yaml) |
| `member.update` | [`member-update.yaml`](../schemas/gateway/events/member-update.yaml) |
| `member.remove` | [`member-remove.yaml`](../schemas/gateway/events/member-remove.yaml) |
| `role.create` | [`role-create.yaml`](../schemas/gateway/events/role-create.yaml) |
| `role.update` | [`role-update.yaml`](../schemas/gateway/events/role-update.yaml) |
| `role.delete` | [`role-delete.yaml`](../schemas/gateway/events/role-delete.yaml) |
| `presence.update` | [`presence-update.yaml`](../schemas/gateway/events/presence-update.yaml) |
| `voice.state` | [`voice-state.yaml`](../schemas/gateway/events/voice-state.yaml) |
| `voice.speaking` | [`voice-speaking.yaml`](../schemas/gateway/events/voice-speaking.yaml) |

## 7. Message and reaction events

The `message.create` and `message.update` payloads are the exact `Message`
object returned by the REST API. They are not a second representation.

- The gateway sends `message.create` after the message and its attachments,
  mentions, and initial reactions are committed.
- `message.update` carries the full replacement message. Clients replace the
  cached object rather than merging fields. An update may change `content` and
  `embeds`; attachments are immutable.
- `message.delete` removes the message and its reactions, mentions, and
  attachments. Clients MUST ignore a delete for a message they do not have.
- Deleting a channel or room that contains messages does not emit one
  `message.delete` per message. Clients remove the channel or room and its
  cached messages from the channel or room event.
- `reaction.add` and `reaction.remove` carry the reaction count after the
  change. `count` may be `0` after a removal. Each recipient updates the cached
  `ReactionSummary` for that emoji and treats `me` as true when `user_id` is the
  authenticated user.
- A reaction event is not emitted when the whole message is deleted; the
  `message.delete` or channel/room deletion covers it.
- The author's `nonce` is never echoed in gateway events. Clients reconcile an
  optimistic send through the REST response or a later retry with the same
  nonce.

Example (test-only values):

```json
{
  "op": "DISPATCH",
  "seq": 42,
  "d": {
    "event": "message.create",
    "data": {
      "id": "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "author": {
        "id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
        "display_name": "Ada Example",
        "avatar_url": null,
        "created_at": "2026-12-08T12:00:00.000Z"
      },
      "content": "Hello from the gateway fixture.",
      "embeds": [],
      "attachments": [],
      "reactions": [],
      "mentions": [],
      "reply_to": null,
      "mention_everyone": false,
      "created_at": "2026-12-08T12:00:00.000Z",
      "edited_at": null
    }
  }
}
```

## 8. Typing events

`typing.start` tells channel viewers that a member is composing. It is
advisory.

- The client trigger is `POST /api/v1/channels/{channel_id}/typing`, defined in
  `messages.md`; the request has no body and returns `204`.
- `expires_at` is the server time after which the indicator MUST be removed.
  Servers SHOULD use a window of 5 to 10 seconds.
- A client MAY suppress its own typing event.
- A server SHOULD rate-limit typing per member and channel to at most one event
  every few seconds. It MUST NOT emit one event per keystroke.
- Typing events are not persisted and are not included in REST responses.
- A stale replayed typing event is ignored when `expires_at` has passed.

## 9. Retention prune events

`messages.pruned` is emitted by the retention worker after it deletes a batch of
old messages. It is one event per affected channel per batch, never one event
per message.

- `channel_id` is the affected channel.
- `deleted_count` is the number of deleted messages in that channel in this
  batch.
- `before_message_id` is the oldest surviving message in that channel after the
  batch, or `null` when no messages remain in the channel.
- If `before_message_id` is non-null, the client deletes cached messages that
  sort older than that message in channel order. If it is `null`, the client
  clears the channel's cached messages.
- `before_message_id` is a boundary supplied by the server. Clients MUST NOT
  sort by message ID or decode it.
- The event does not replace `message.delete` for user-initiated deletes. A
  manual delete still emits `message.delete`; retention uses
  `messages.pruned` to coalesce batches.
- Read-state fallbacks and reply references follow
  [`retention.md`](retention.md) and [`messages.md`](messages.md).

Example (test-only values):

```json
{
  "op": "DISPATCH",
  "seq": 48,
  "d": {
    "event": "messages.pruned",
    "data": {
      "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "before_message_id": "msg_01ARZ3NDEKTSV4RRFFQ69G5FAV",
      "deleted_count": 250
    }
  }
}
```

Retention is off by default. When it is disabled, no `messages.pruned` events
are emitted.

## 10. Room, channel, member, and role events

- `room.create`, `room.update`, `room.delete`, `channel.create`,
  `channel.update`, and `channel.delete` mirror the REST objects. Clients apply
  the same ordering rules as REST list responses.
- `room.delete` means the room and every channel in it are gone. Clients remove
  the room, its channels, and their cached messages. The gateway MAY also emit
  `channel.delete` for each channel; clients MUST tolerate either sequence.
- `channel.create` is sent only to members who can view the new channel. A
  channel whose overwrites hide it from a member is not leaked to that member.
- `channel.delete` and `channel.update` are sent to members who could view the
  channel before the change. If the change hides the channel from a member, that
  member receives no further channel events.
- `member.add`, `member.update`, and `member.remove` are nest-scoped. They carry
  the same `Member` object as the REST member list. A member update covers
  nickname, role assignment, timeout changes, and changes to the embedded user
  profile such as display name or avatar.
- `role.create` and `role.update` carry the full `Role`. `role.delete` carries
  the role ID; clients remove the role from cached members. The default
  `@everyone` role cannot be deleted.
- The joining member receives their own `member.add` after `READY`, in addition
  to the user in `READY`. Clients MUST tolerate it.
- The gateway does not emit a `member.update` for a presence change; use
  `presence.update`.

## 11. Presence events

`presence.update` is nest-scoped and carries `{user_id, status}`.

- Known `status` values are `online`, `idle`, `dnd`, and `offline`. Unknown
  values are treated as an unknown presence, not as an error.
- A member with no presence event is treated as `offline`.
- After `READY`, the gateway SHOULD send a `presence.update` for each member who
  is currently online. It does not need to send one for every offline member,
  because offline is the default.
- Presence is per connection. A user with multiple devices is online until the
  last connection closes; the server decides how to aggregate that state.
- Presence is advisory. It MUST NOT be used for authorization.

## 12. Voice events

P04 defines media signaling in [`media.md`](media.md). This section defines the
two voice dispatches. Voice state changes are REST operations on
`/api/v1/channels/{channel_id}/voice`; the server fans out `voice.state`. SDP
and ICE travel in `VOICE_SIGNAL`, which is not a dispatch and does not consume a
sequence number.

`voice.state` carries the shared `VoiceState` object:

```json
{
  "channel_id": "chn_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "user_id": "usr_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "self_mute": false,
  "self_deaf": false,
  "server_mute": false,
  "server_deaf": false,
  "voice_session_id": "test-only-voice-session-0001",
  "self_video": false,
  "self_stream": false
}
```

- `channel_id` is the voice or video channel, or `null` when the member left
  voice. A null state removes the member from the voice roster.
- `self_mute` and `self_deaf` are the member's own settings. `server_mute` and
  `server_deaf` are moderator-imposed.
- `voice_session_id` is optional and identifies the session. It is not a
  credential. It is omitted when the member is not in voice.
- `self_video` and `self_stream` are optional and default to false. They are
  true only when the member is publishing a camera or screen track and holds
  `STREAM`.
- The fields not listed as optional are required in every event. A client that
  receives a null `channel_id` discards the session and its PeerConnection.
- `voice.speaking` is a transition event: `speaking` true when the member starts
  speaking, false when they stop. It is advisory and rate-limited.
- Voice events are channel-scoped and require `VIEW_CHANNEL`. Joining requires
  `CONNECT`; publishing audio requires `SPEAK`; publishing video or screen
  shares requires `STREAM`.
- After `READY`, the gateway SHOULD send `voice.state` for each current voice
  participant that the user can see.
- Voice sessions end when the gateway connection closes, the member loses
  access, or the member leaves. There is no voice resume; reconnect and join
  again.

## 13. Unknown events and future growth

The catalog is not exhaustive for all future v1 releases. A new event type is
additive and needs its own schema, fixture, changelog entry, and compatibility
note. Clients written against this catalog MUST still ignore unknown events and
advance their sequence, even if the event arrives in the middle of a known
sequence range.
