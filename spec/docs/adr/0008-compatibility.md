# ADR 0008 — Additive-only v1 and immutable release tags

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Nests, clients, and flocks update independently. A client may be months older
than the nest it connects to. A central service cannot coordinate upgrades. The
contract therefore has to make old peers safe by default.

## Decision

- v1 is additive-only. Fields, endpoints, opcodes, events, error codes,
  permission bits, and ID prefixes are never removed or renamed within v1.
- Unknown fields, events, error codes, permission bits, and response headers are
  ignored by clients.
- A breaking change requires a new major version (`v2`) and a migration guide.
- Deprecations receive at least two minor releases and twelve months of notice,
  whichever is longer. Deprecated items remain functional until a major
  version.
- Spec versions use `MAJOR.MINOR.PATCH`; draft and candidate releases use a
  prerelease suffix such as `1.0.0-rc.1`.
- Release tags are `spec-v<version>`, annotated, and immutable. A correction
  ships as a new tag; a published tag is never moved or deleted.
- Downstream repositories vendor a snapshot with a SHA-256 manifest and record
  the spec version and source commit.

## Consequences

- New behavior is opt-in through feature flags or new optional fields.
- Removing a mistake before the first stable release is allowed as a
  pre-release correction; after `1.0.0`, it requires v2.
- Release tags are the compatibility boundaries, not branch heads.
- The compatibility matrix tracks adoption, not intent.

## References

- [Versioning and releases](../versioning.md)
- [Compatibility](../compatibility.md)
- [Contracts and snapshots](../contracts.md)
