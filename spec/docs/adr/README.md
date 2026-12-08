# Architecture decision records

Status: accepted. These ADRs record the decisions that shape the Huginn v1 wire
contract. They explain why the bytes look the way they do; the schemas and
normative documents still define the bytes.

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-wire-model.md) | REST, WebSocket, and JSON as the wire model | accepted |
| [0002](0002-schema-toolchain.md) | OpenAPI 3.1, AsyncAPI 3, and JSON Schema 2020-12 | accepted |
| [0003](0003-identifiers.md) | ULID identifiers with type prefixes | accepted |
| [0004](0004-identity-and-tokens.md) | Ed25519 challenge-response and rotating tokens | accepted |
| [0005](0005-pagination.md) | Opaque cursors and message `before`/`after`/`around` | accepted |
| [0006](0006-gateway-session.md) | Gateway sequence numbers, heartbeat, and resume | accepted |
| [0007](0007-errors-and-request-ids.md) | One error envelope and request IDs | accepted |
| [0008](0008-compatibility.md) | Additive-only v1 and immutable release tags | accepted |
| [0009](0009-media-signaling.md) | REST voice state plus `VOICE_SIGNAL` signaling | accepted |

Add a new ADR when a decision changes the architecture or the compatibility
policy. Do not rewrite an accepted ADR to hide a reversal; supersede it and link
both directions.
