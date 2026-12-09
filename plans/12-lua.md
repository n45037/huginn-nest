# N12 — Lua runtime

Status: in progress
Goal: Run owner-installed Lua scripts in a sandboxed, capability-scoped runtime
with event hooks, a `huginn` API module, persistent per-script storage, and an
operator lifecycle. Advertise `features.lua` when the runtime is enabled.
Prerequisites: N07 permissions, N05 messages, N06 members, N10 voice state.
Read first: `docs/PLAN.md` §8, `spec/docs/permissions.md`,
`spec/docs/events.md`, `internal/permissions`, `internal/domain`.

## Protocol status

The pinned `1.0.0-rc.1` snapshot defines **no** Lua admin endpoints, command
discovery events, or script fields. This chunk therefore does not add a wire
surface:

- Script lifecycle (add/list/enable/disable/logs/remove) is operator CLI only,
  following the N06 invite and N07 role-assignment precedent.
- `on_command` is dispatched from ordinary `message.create` content that starts
  with `!<registered-command>`. There is no client command-discovery message.
- `on_member_leave` is wired to the internal runtime API but has no producer
  because the nest has no member-leave or `member.remove` flow yet (N07 gap).

Recorded gaps are repeated in `docs/PROGRESS.md`.

## Tasks (5 max)

- [x] Task 1 — schema, store, config, and runtime types
  - Migration `0009_lua`: scripts, per-script storage, bounded logs, and a
    settings revision counter for live reload.
  - `internal/store/lua.go`: script CRUD, storage get/set, log append/list,
    revision bump/read, owner lookup.
  - `[lua]` config (`enabled`, `timeout_ms`, `memory_mb`) and validation.
  - `internal/lua` types: capabilities, hooks, scripts, event shapes, limits.
- [ ] Task 2 — sandbox worker and process runner
  - Child-process sandbox (`nest lua-worker` / test re-exec) with only `base`,
    `table`, `string`, `math`; dangerous base functions removed.
  - Wall-clock timeout, RSS/heap watchdog with a hard child exit, bounded output
    and call counts.
  - Parent runner: JSON-lines job protocol, synchronous capability RPC,
    stderr capture, kill on timeout.
- [ ] Task 3 — `huginn` module, hooks, storage, and commands
  - `huginn.send_message`, `reply`, `get_member`, `register_command`,
    `storage_get`, `storage_set`, `log`.
  - Hook discovery at load; `on_message`, `on_member_join`, `on_member_leave`,
    `on_voice_state`, `on_command`.
  - Capability enforcement in both the child and the parent; storage quota;
    log rate limiting; command registry with conflict detection.
- [ ] Task 4 — host wiring and operator CLI
  - Asynchronous event queue with drop accounting and revision-based reload.
  - Host adapters: script messages as the script owner with permission checks
    and `message.create` publication; member and voice event fan-out.
  - `nest lua add/list/enable/disable/logs/remove`; `features.lua`; startup and
    shutdown wiring.
- [ ] Task 5 — security tests and docs
  - Forbidden APIs, infinite loop, memory bomb, capability denial, storage
    quota, command conflicts, reload, and host permission tests.
  - `docs/lua.md`; update architecture/security/deployment/README/PLAN, example
    config, and `.env.example`.

## Acceptance criteria

- A script cannot access `os`, `io`, `package`, `debug`, `require`, `dofile`,
  `loadfile`, `load`, or `loadstring`.
- A runaway script is terminated without affecting the nest process.
- Every side effect is capability-checked in the parent, not only in Lua.
- Script messages are authored by the script owner and require the owner's
  live `SEND_MESSAGES` permission.
- Script storage is per-script, bounded, and survives restarts.
- Disabled scripts do not run; script changes are visible without a restart
  through the revision counter.
- `make check`, `go test -race ./...`, `make spec-check`, and `git diff --check`
  are green.

## Verification

- `make check`
- `go test ./internal/lua/ -count=1 -v`
- `go test -race ./internal/lua/ ./internal/http/ ./internal/store/`
- `make spec-check`
- Real-binary smoke test: add/enable a script, send a message, observe the
  script reply, check logs, disable, and confirm no further replies.

## Stop rule

Do not start N13. Update `docs/PROGRESS.md` and hand off.
