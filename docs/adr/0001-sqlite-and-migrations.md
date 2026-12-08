# ADR-0001: SQLite, modernc.org/sqlite, and automatic forward-only migrations

Status: accepted
Date: 2026-12-08

## Context

The nest must run from one binary plus a data directory, stay operable by one
person, and eventually support large message histories with asynchronous
retention. The repository contract fixes SQLite with WAL, `busy_timeout`,
`foreign_keys=ON`, and `auto_vacuum=INCREMENTAL`, and requires forward-only
migrations that can be backed up before destructive changes.

## Decision

- Use SQLite through `modernc.org/sqlite`, the pure-Go implementation, so
  cross-compiled static binaries and `CGO_ENABLED=0` builds work.
- Encode pragmas in the DSN so every pooled connection gets them:
  `journal_mode(WAL)`, `busy_timeout`, `foreign_keys(ON)`, and
  `auto_vacuum(INCREMENTAL)`.
- Create the data directory with mode 0700 and the database, WAL/SHM files, and
  nest key with mode 0600.
- Keep migrations as embedded `.sql` files in `migrations/`, exposed through
  `migrations.FS`.
- Apply migrations automatically at startup before the HTTP listener starts:
  - create `schema_migrations` if needed;
  - apply unapplied files in lexical order, one transaction per file;
  - record each version only after its SQL and insert commit.
- Refuse to start when an existing database lacks incremental auto-vacuum,
  because the pragma only takes effect before the first table is created.
  Converting requires a one-time `VACUUM` documented in `docs/deployment.md`.
- Keep a PostgreSQL adapter path behind the store interface for later.

## Consequences

- Upgrades are: back up the data directory, replace the binary, start. There is
  no separate migration command.
- Re-running migrations is safe and cheap.
- There is no down migration path. Restoring a backup and the previous binary is
  the rollback plan.
- A future long-running migration must be expanded into safe steps; automatic
  startup migrations must stay fast.
- SQLite write contention is bounded by WAL, `busy_timeout`, a small pool, and
  a single-writer discipline in store methods. The store interface is the seam
  for a future PostgreSQL implementation.
