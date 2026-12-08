# PROGRESS.md — Huginn Nest

Updated: 2026-12-08 by OpenCode (bootstrap)

## Hand-off

- **Last session:** 2026-12-08 — wrote repository operating docs only. No application code.
- **Current chunk:** N01 — Foundation and meta. Status: not started.
- **Build/test:** no Go module, no Makefile, no CI. `make check` does not exist yet.
- **What works:** `AGENTS.md`, `docs/PLAN.md`, `plans/01-foundation.md`, and this hand-off define the repo contract and the first chunk.
- **What is stubbed/broken:** everything else. No `go.mod`, no migrations, no `spec/` snapshot, no git repository.
- **Next task:** N01 task 1 — initialize the Go module and a Fiber v3 app with config, `slog`, and graceful shutdown.
- **Traps:**
  - `auto_vacuum=INCREMENTAL` must be set when the SQLite database is created. Enabling it later requires a one-time `VACUUM`.
  - Retention is off by default and must never block message inserts.
  - Attachment files are deleted through `pending_file_deletions`, never inline in a request.
  - Do not invent protocol fields, opcodes, or events. The vendored spec is normative.
  - Enforce every permission server-side; UI gating is not security.
  - Do not log tokens, private keys, message contents, or IP addresses without a retention policy.
- **Commands:** none yet. N01 adds `make dev`, `make test`, `make lint`, `make check`, and `make sync-spec`.
- **Open questions:**
  - When does the Postgres adapter land? v1.1 is the current assumption.
  - What is the default TURN story for operators behind NAT?
  - Lua runtime final choice after the N12 spike.

## Current state

| Item | State |
|---|---|
| Git repository | not initialized |
| Go module | missing |
| Fiber app | missing |
| SQLite schema | missing |
| Protocol snapshot | missing |
| Docker image | missing |
| CI | missing |
| First chunk file | `plans/01-foundation.md` |

## Session log

### 2026-12-08 — bootstrap docs
- Wrote `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, and `plans/01-foundation.md`.
- No code, tests, or commits.
