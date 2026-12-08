# ADR 0002 — OpenAPI 3.1, AsyncAPI 3, and JSON Schema 2020-12

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

The protocol needs machine-checkable REST and gateway descriptions plus shared
payload schemas that several repositories can vendor. The toolchain must
validate the documents in CI and generate structural types without making a
particular language authoritative.

## Decision

- REST APIs are described with OpenAPI 3.1.
- The gateway is described with AsyncAPI 3.
- Shared and per-surface payloads are JSON Schema 2020-12 files under
  `schemas/`.
- Golden and invalid fixtures are JSON files mapped to schemas in
  `fixtures/manifest.yaml`; every schema must have at least one golden fixture.
- The repository uses Redocly for OpenAPI linting, the AsyncAPI parser for the
  gateway, and Ajv 2020-12 for fixtures.
- Generated Go and Rust types are structural build artifacts, not a source of
  truth.

## Consequences

- The schemas are the normative bytes; OpenAPI and AsyncAPI reference them
  rather than duplicating shapes.
- A schema change requires a fixture change and a changelog entry.
- Tooling versions are pinned in `package-lock.json`; install scripts are
  disabled for supply-chain hygiene.
- A different generator or validator can be added without changing the
  contract.

## References

- [Code generation](../codegen.md)
- [Contracts and snapshots](../contracts.md)
- [Fixture manifest](../../fixtures/manifest.yaml)
