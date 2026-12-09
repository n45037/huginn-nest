# Lua scripting

The nest can run owner-installed Lua scripts in a sandboxed child process. The
runtime is opt-in, closed by default, and has **no wire surface** in the pinned
`1.0.0-rc.2` protocol. Script lifecycle is an operator CLI, matching how invites
and role assignment avoid inventing endpoints.

## Enabling

```toml
[lua]
enabled = true
timeout_ms = 500
memory_mb = 32
```

Environment overrides: `HUGINN_LUA_ENABLED`, `HUGINN_LUA_TIMEOUT_MS`,
`HUGINN_LUA_MEMORY_MB`. When enabled, `/.well-known/huginn` and
`GET /api/v1/nest` advertise `features.lua: true`. No script runs while
`enabled = false`, but installed scripts and their storage remain in the
database.

## Operator lifecycle

```bash
# Install and enable a script. Validation compiles it first.
nest lua add --name welcome --file welcome.lua \
  --capabilities messages.read,messages.send,members.read,storage --enable

nest lua list
nest lua logs welcome --limit 20
nest lua disable welcome
nest lua enable welcome
nest lua remove welcome
```

- `add` validates the name, source (UTF-8, at most 256 KiB), capability
  manifest, and compiles the script in a dry-run sandbox. Messages and storage
  writes are blocked during validation; commands are discovered, not persisted.
- The default owner is the earliest account with `is_owner = 1`. Use
  `--owner usr_...` to choose another account. A script always acts as its
  owner and inherits the owner's live permissions.
- Scripts are disabled by default; pass `--enable` or run `nest lua enable`.
- Every change bumps `lua.revision` in `nest_settings`. A running nest notices
  the revision before the next event and reloads scripts without a restart.
- Logs are capped at the newest 1000 lines per script.

## Script shape

A script is a Lua 5.1 chunk. Define any of these globals:

| Hook | Fires when | Event fields |
|---|---|---|
| `on_message(message)` | A committed `message.create` in a channel the owner can view | `id`, `channel_id`, `author_id`, `author_name`, `content`, `reply_to`, `created_at`, `edited_at` |
| `on_command(command)` | A message starts with `!<registered-command>` | `name`, `args`, `message` (same shape as `on_message`) |
| `on_member_join(member)` | A new account is registered | `user_id`, `display_name`, `nickname`, `joined_at`, `is_owner`, `roles` |
| `on_member_leave(member)` | Reserved; no producer yet | Same as join |
| `on_voice_state(state)` | A committed `voice.state` in a channel the owner can view | `channel_id`, `state` |

The top level of the chunk runs when the script is loaded and on every hook
invocation (each invocation gets a fresh Lua state). Keep it to declarations,
`huginn.register_command`, and simple setup. Top-level side effects are allowed
but run again for each event.

```lua
huginn.register_command("echo", "Reply with the supplied text")

function on_message(message)
  if string.sub(message.content, 1, 5) == "ping:" then
    local id, err = huginn.send_message(message.channel_id, "pong:" .. string.sub(message.content, 6))
    if err then
      huginn.log("warn", "send failed: " .. err)
    end
  end
end

function on_command(command)
  local id, err = huginn.send_message(command.message.channel_id, command.args)
  huginn.log("info", "echoed as " .. tostring(id))
end
```

Commands are plain message text. The pinned contract has no command-discovery
event, so clients cannot enumerate them; announce commands in channel topics or
documentation. A command `!name args` is case-sensitive and must match
`^[a-z][a-z0-9_-]{0,31}$`.

## `huginn` module

| Function | Capability | Result |
|---|---|---|
| `huginn.send_message(channel_id, content)` | `messages.send` | message ID, or `nil, error` |
| `huginn.reply(message, content)` | `messages.send` | message ID, or `nil, error` |
| `huginn.get_member(user_id)` | `members.read` | member table, or `nil, error` |
| `huginn.register_command(name, description)` | `messages.read` | `true`, or `nil, error` |
| `huginn.storage_get(key)` | `storage` | string or `nil` |
| `huginn.storage_set(key, value)` | `storage` | `true`, or `nil, error` |
| `huginn.log(level, message)` | none | `true`; level is `debug`, `info`, `warn`, or `error` |

`print(...)` is redirected to an `info` log line. Log lines are truncated to
1000 bytes, and at most 100 lines are stored per invocation.

Script messages are authored by the script owner, require the owner's live
`VIEW_CHANNEL` and `SEND_MESSAGES` permissions, are rate-limited to 60 per
script per minute, and publish ordinary `message.create` dispatches. They do not
re-enter Lua hooks, so a script cannot trigger itself recursively.

## Capabilities

| Capability | Grants |
|---|---|
| `messages.read` | `on_message`, `on_command`, `register_command`; the owner must still see the channel |
| `messages.send` | `send_message` and `reply` as the owner |
| `members.read` | `on_member_join`, `on_member_leave`, `get_member` |
| `voice.read` | `on_voice_state`; the owner must still see the voice channel |
| `storage` | `storage_get` and `storage_set` |

Unknown capabilities are rejected at install time. The Lua side checks the
manifest, and the parent process re-checks every host call; the child is not a
security boundary.

## Sandbox and limits

Each hook invocation runs in a short-lived copy of the `nest` binary
(`nest lua-worker`) with an empty environment. The child:

- opens only the base, table, string, and math libraries;
- removes `dofile`, `loadfile`, `load`, `loadstring`, `getfenv`, `setfenv`,
  `collectgarbage`, `module`, `require`, `newproxy`, and debugging helpers;
- does not open `os`, `io`, `package`, `debug`, `coroutine`, or `channel`, so
  there is no filesystem, network, process, or module access;
- has no database, key, or configuration access; side effects are JSON-line RPC
  calls that the parent validates.

| Limit | Default | Enforcement |
|---|---|---|
| Wall clock | 500 ms | Lua context deadline; parent kills the child after the budget plus 3 s |
| Memory | 32 MiB | child-side 25 ms heap watchdog exits the process with code 3 |
| Host calls | 50 per invocation | child and parent |
| Log lines | 100 per invocation | child |
| Storage | 64 KiB per script, 8 KiB per value | child and parent |
| Source | 256 KiB | install-time validation |
| Scripts | 64 total | install-time count |
| Scripts per event | 8 | runtime fan-out |
| Event queue | 256 events | non-blocking; drops are counted and logged |

The wall-clock limit is the instruction budget: gopher-lua v1.1.2 has no
instruction hook. A CPU loop is stopped at the deadline; the parent process
never shares memory with the child.

## Events and audience

- Message hooks only run when the script owner currently has `VIEW_CHANNEL`.
  Channel overwrites, role changes, and bans take effect immediately because the
  check runs per event.
- Member hooks are nest-wide; `members.read` corresponds to the authenticated
  member-list API.
- Voice hooks receive committed `voice.state` events, including leave
  (`channel_id` is still the channel that emitted the event; inspect `state`).
- Queue overflow drops the newest event instead of blocking the request path.

## Operational notes

- Scripts are trusted code with the owner's permissions, but not the nest's
  ambient authority. Only install scripts you have reviewed.
- The child process is disposable and can be killed by the nest or by the OS
  without affecting SQLite or the listener.
- `nest lua logs <name>` reads the persisted log table; the child never writes
  to stdout directly.
- Attachments, embeds, and replies are not exposed through the script API in
  v1; script messages carry text only.

## Known gaps

- The pinned protocol has no Lua admin API, command-discovery event, or script
  schema. Lifecycle is CLI-only and commands are discovered out of band.
- gopher-lua v1.1.2 has no UTF-8 library and no instruction-count hook. The
  sandbox provides wall-clock and memory limits instead.
- `on_member_leave` is wired but has no producer because the nest has no
  member-leave or `member.remove` flow yet.
- The memory watchdog samples the heap; a very fast allocation can reach the
  OS limit before the sample. The child process boundary keeps the nest safe.
- There is no per-script CPU accounting across invocations and no sandbox pool;
  every hook invocation starts a process.
