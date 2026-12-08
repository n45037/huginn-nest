# ADR 0001 — REST, WebSocket, and JSON as the wire model

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Huginn needs one contract that a Go server, a Rust desktop client, and a public
directory service can implement independently. The protocol carries both
request/response state changes and low-latency fan-out events. It must be
debuggable with ordinary HTTP and WebSocket tools and must not require a
specific language runtime or RPC framework.

## Decision

- State-changing and query operations use JSON over HTTPS under `/api/v1`.
- Realtime events use JSON text frames over WSS on the gateway path advertised
  by the nest well-known document.
- The two surfaces share the same JSON Schemas for payloads where they overlap.
- There is no GraphQL, gRPC, server-sent events, or binary framing in v1.
- Binary data such as attachments and SDP media is carried outside the JSON
  contract: attachments use HTTP upload/download, and media uses WebRTC.

## Consequences

- Every operation is inspectable with curl, browser tools, or a WebSocket
  client.
- The contract has two entry points and must keep their version negotiation
  aligned.
- Large payloads and media are not squeezed into JSON.
- A future binary or RPC surface would be additive and would need its own
  versioning; it cannot replace the v1 paths without a major version.

## References

- [Protocol conventions](../conventions.md)
- [Gateway](../gateway.md)
- [OpenAPI nest v1](../../openapi/nest.v1.yaml)
- [AsyncAPI gateway v1](../../asyncapi/gateway.v1.yaml)
