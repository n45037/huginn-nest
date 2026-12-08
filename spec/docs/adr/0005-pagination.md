# ADR 0005 — Opaque cursors and message before/after/around

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Lists and message history need stable pagination without exposing database
offsets or implementation-specific sort keys. Message clients also need to jump
backwards, forwards, or around a known message.

## Decision

- Every list endpoint returns the shared `PageInfo` object with opaque `next`
  and `prev` cursors and `has_more`.
- Cursors are opaque strings valid only for the endpoint and filter set that
  produced them. An expired or mismatched cursor returns
  `400 invalid_cursor`.
- Message history accepts at most one of `before`, `after`, or `around`.
  Supplying more than one is `400 invalid_request`.
- `before` and `after` are message-ID boundaries; `around` centers a page on a
  message ID.
- The server decides page size within the advertised limits. Clients do not
  assume a fixed count.

## Consequences

- Implementations can change their internal pagination strategy without a wire
  change.
- Cursors can expire; clients restart without a cursor instead of retrying one
  forever.
- Message history can be fetched in both directions without offsets.
- A cursor is not a security token, but it must not leak private data and must
  be validated against the filter set.

## References

- [Protocol conventions: pagination](../conventions.md)
- [Messages](../messages.md)
- [Common page schema](../../schemas/common/page.yaml)
