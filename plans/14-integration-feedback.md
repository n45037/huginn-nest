# N14 — Integration feedback

Status: in progress
Goal: close the non-deferred integration gaps against protocol `1.0.0-rc.2`:
flock registration, the missing nest REST operations, the typing trigger, and
room/channel gateway events.
Prerequisites: N13 complete; protocol `1.0.0-rc.2` vendored; `make check` green.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`,
`docs/architecture.md`, `docs/auth.md`, `docs/gateway.md`, `docs/messages.md`,
`docs/deployment.md`, the vendored `spec/docs/flock.md`, this file.

## Tasks (5 max)

- [x] **Task 1 — Flock registration client and CLI.** Vendor RC.2. Add
  `internal/flock` for flock well-known discovery, challenge acquisition,
  canonical Ed25519 signing, register/update/delete, and status. Add
  `nest flock register|update|delete|status --url`. Set
  `features.flock_registration` to true and update the well-known tests.
- [x] **Task 2 — Private flock operator page.** Serve a self-contained
  HTML/CSS/JS page from the admin listener at `/flock`. It must keep the nest
  key server-side, accept the admin token in `sessionStorage`, list/register/
  update/delete one flock URL, show nest ID/public URL/status, and use the
  `internal/flock` client. No public exposure.
- [x] **Task 3 — Missing REST operations.** Implement owner-only
  `PATCH /api/v1/nest`, `PATCH /api/v1/users/@me`, and
  `GET /api/v1/users/{user_id}` with store/domain tests and the documented
  response shapes.
- [x] **Task 4 — Typing and structure events.** Add
  `POST /api/v1/channels/{channel_id}/typing` with a per-member/per-channel
  rate limit and `typing.start` publication. Publish `room.*` and `channel.*`
  dispatches from committed room/channel mutations with the documented
  audiences. Keep `member.remove` unproduced because there is no removal flow.
- [x] **Task 5 — Verification and hand-off.** Update docs, run `make check`,
  `go test -race ./...`, `make spec-check`, exercise the admin page and flock
  flow against a disposable flock if available, update `docs/PROGRESS.md`, and
  commit.

## Acceptance criteria

- `spec/` is the complete `1.0.0-rc.2` snapshot; `make spec-check` passes.
- Flock registration uses the exact canonical bytes and the nest key; private
  keys never leave the nest and are never logged.
- The admin page is unavailable on the public listener and requires the admin
  token when one is configured.
- The three missing REST operations match the pinned schemas and enforce the
  documented permissions.
- Typing is non-persistent, rate-limited, and emits `typing.start` with the
  correct audience; hidden channels return `404`.
- Room/channel mutations emit the matching dispatches after commit.
- Existing v1 behavior and tests remain green; new tests cover failure paths.
- `make check` and `go test -race ./...` pass.
- `docs/PROGRESS.md` records residual gaps and the exact next task.

## Stop rule

Stop after the N14 hand-off. Do not start a new chunk in this session.
