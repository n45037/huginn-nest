# ADR 0003 — ULID identifiers with type prefixes

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

IDs must be generated offline by a nest, sort roughly by creation time, remain
opaque to clients, and be recognizable in logs and fixtures. A single numeric
sequence would leak volume and complicate multi-nest use. A bare UUID would not
carry a type hint.

## Decision

- IDs use a Crockford base32 ULID with a lowercase type prefix:
  `usr_`, `msg_`, `chn_`, `rm_`, `nst_`, `inv_`, `att_`, `role_`, and `rpt_`.
- The wire form is the prefix, an underscore, and the 26-character ULID.
- IDs are opaque to clients. Clients MUST NOT parse timestamps, derive
  permissions, or assume lexical ordering beyond what a documented endpoint
  guarantees.
- The type prefix is part of the ID and is validated by schemas.

## Consequences

- IDs are sortable and human-scannable without exposing a central sequence.
- A mismatched prefix is a schema error, which catches wiring mistakes early.
- Adding a new resource type adds a prefix; it never changes an existing one.
- Clients that need creation time read the explicit timestamp field, not the
  ID.

## References

- [Protocol conventions: identifiers](../conventions.md)
- [Fixture manifest](../../fixtures/manifest.yaml)
