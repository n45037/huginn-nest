# N06 — Invites and members

Status: complete
Goal: add invite codes with expiry/use limits, the invite-only registration gate,
the member REST surface (list/get/nickname update), and `member.add` /
`member.update` gateway dispatches.
Prerequisites: N05 complete; `make check` green; `spec/` pinned at
`1.0.0-rc.1`.
Read first: `AGENTS.md`, `docs/PLAN.md`, `docs/PROGRESS.md`, this file,
`spec/schemas/nest/member*.yaml`, `spec/schemas/gateway/events/member-*.yaml`,
`spec/docs/conventions.md` section 7.4, `spec/docs/events.md` section 10,
`spec/openapi/nest.v1.yaml` (Members), and `spec/docs/permissions.md`.

## Protocol gaps recorded before coding

- The pinned contract has **no invite management REST surface**. There is no
  create/list/revoke endpoint in `spec/openapi/nest.v1.yaml`; the only normative
  invite behavior is `invite_code` on `POST /api/v1/auth/register`, with
  `403 registration_closed` (`details.invite_required = true`) and
  `403 invalid_invite`. N06 does not invent HTTP endpoints. Invite creation,
  listing, and revocation are exposed as local operator commands on the `nest`
  binary (`nest invite ...`); redemption happens only through registration.
  If the protocol later defines the endpoints, they can call the same store.
- The contract has no leave, kick, or self-remove endpoint in N06. The
  `member.remove` dispatch schema exists, but nothing in this chunk can trigger
  it; N07 moderation (kick/ban) owns the first emitter.
- Role assignment is explicitly later: the `Member` schema says role assignment
  is read-only in this phase. N06 emits `roles: []`; role CRUD and assignment
  are N07.
- The invite code format is not specified. N06 uses a 32-character base64url
  token from 24 random bytes, stores only its SHA-256 hash, and never logs it.
- Invite-only mode has no implicit first-user exemption. A fresh nest with
  `auth.registration = "invite"` needs an invite created with
  `nest invite create` before the first account can register.

## Tasks (5 max)

- [x] **Task 1 — Invite schema, store, and operator commands.**
  - Migration `0005_invites_members`: `invites` table (`id`, `code_hash`,
    `created_by`, `created_at`, `expires_at`, `max_uses`, `uses`, `revoked_at`)
    plus `users.nickname` and `users.timeout_until` for the Member projection.
  - Store methods: create, list, revoke, and atomic consume inside
    `RegisterUser`; `uses < max_uses` with `max_uses = 0` meaning unlimited;
    expired/revoked/exhausted/unknown all return `store.ErrInvalidInvite`.
  - Generate 32-character base64url codes; hash with SHA-256; never store or log
    the raw code.
  - Operator commands: `nest invite create [--expires 168h] [--max-uses 1]`,
    `nest invite list`, `nest invite revoke <invite_id>`. The created code is
    printed once to stdout.
  - Tests: code generation/hash, create/list/revoke, expiry, max uses, revoked,
    unknown, unlimited uses, and rollback leaves an invite unconsumed.

- [x] **Task 2 — Invite-only registration gate.**
  - Add `auth.registration = "invite"` (open | invite | closed) and the
    `HUGINN_AUTH_REGISTRATION` override; keep `"closed"` as reject-all.
  - Invite mode: an absent/empty code returns `403 registration_closed` with
    `details.invite_required = true`; an unknown/expired/exhausted/revoked code
    returns `403 invalid_invite`.
  - Consume the invite in the same transaction as the challenge and account
    insert; any failure rolls back both and must not consume the invite.
  - Never include the invite code in audits, logs, or errors.
  - Tests: missing/blank code, valid redemption, reuse beyond max uses, expired,
    revoked, unknown, open mode ignores a code, closed mode rejects all, and
    failed username/challenge registration leaves the invite usable.

- [x] **Task 3 — Member store, domain, and REST API.**
  - `store.Member` projection: `id`, `display_name`, `avatar_url`,
    `created_at`, `nickname`, `timeout_until`, `is_owner`, and empty `roles`.
  - Store: paged list ordered by join time `(created_at, id)`, get by ID, and
    nickname update with `updated_at`.
  - Domain: `usr_` ID validation, nickname trim and 1–64 rune bounds, explicit
    null clears, omitted field is rejected.
  - Routes:
    - `GET /api/v1/nest/members`
    - `GET /api/v1/nest/members/{user_id}`
    - `PATCH /api/v1/nest/members/{user_id}`
  - PATCH: a member may update their own nickname; another member requires
    `MANAGE_ROLES` (owner under the stub). Unknown body fields are ignored.
  - Member JSON matches the pinned schema exactly: `user` is a `UserSummary`,
    `roles` is `[]` (never null), `timeout_until` is null, `joined_at` is the
    account `created_at`.
  - Tests: list ordering/pagination, get, own nickname, other member forbidden,
    owner allowed, null clears, empty/too-long nicknames, unknown/malformed IDs,
    and exact JSON shape.

- [x] **Task 4 — Gateway member events and self membership.**
  - Publish `member.add` with the full REST `Member` after a committed
    registration; publish `member.update` after a committed nickname change.
  - A fresh (non-resumed) gateway session receives its own `member.add` after
    `READY`, as the event contract requires. Resumed sessions do not get it
    again. No new opcode or client input is added.
  - `member.remove` stays unimplemented until N07 has a trigger; record it.
  - Tests: registration event payload equality, nickname update event payload,
    self member.add after READY, no self event on resume, and closed hub never
    fails a committed REST mutation.

- [x] **Task 5 — Docs, verification, and hand-off.**
  - Add `docs/members.md`; update `docs/auth.md`, architecture, gateway,
    security, deployment, README, PLAN, `.env.example`, and `nest.example.toml`.
  - Run `make check`, `go test -race ./...`, `make spec-check`, `git diff
    --check`, Docker build/start, and a real-binary smoke test covering invite
    creation, invite-only registration, member list/get/patch, and member
    gateway events.
  - Update `docs/PROGRESS.md` with a complete hand-off and stop at the N06
    boundary.

## Acceptance criteria

- Invite-only registration consumes an invite exactly once, atomically with
  account creation; failures do not consume it.
- Unknown, expired, exhausted, and revoked codes return `403 invalid_invite`;
  a missing code returns `403 registration_closed` with `invite_required`.
- Invite codes are never stored raw, logged, or included in audit rows.
- Member list is ordered by join time and uses opaque scoped cursors.
- Member JSON matches the pinned `Member` schema exactly, including empty
  `roles` and null `timeout_until`.
- A member may change only their own nickname unless they hold `MANAGE_ROLES`.
- `member.add` and `member.update` carry the exact REST `Member` object.
- A fresh session receives its own `member.add` after `READY`; resume does not
  duplicate it.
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
- Docker image built; container `/readyz` returned `ready` and Docker health became `healthy`.
- Real-binary smoke test: `nest invite create` → invite-only server → registration with the code → `registration_closed` without a code → `invalid_invite` on reuse → member list/get/nickname → gateway `READY` with the self `member.add` → `presence.update` → `nest invite list` showed `exhausted` → `nest invite revoke` → `revoked`.

## Stop rule

Do not start N07. Update `docs/PROGRESS.md` with a complete hand-off and stop.
