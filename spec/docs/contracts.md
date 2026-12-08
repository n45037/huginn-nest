# Specification snapshots and contract checks

Status: tooling. This document defines how a Huginn implementation vendors a
pinned protocol snapshot and how CI proves that the snapshot is unmodified and
internally consistent.

## Why a snapshot

`huginn-nest`, `huginn-client`, and `huginn-flock` must implement the same wire
contract. Vendoring a moving branch makes drift invisible; vendoring a snapshot
with hashes makes drift a failing check. The snapshot contains the normative
documents, schemas, and fixtures. It deliberately excludes the development plan,
progress notes, CI configuration, and repository governance.

## Build a snapshot

```bash
make snapshot
```

Output: `dist/spec-snapshot/`. The directory contains:

- `SPEC_VERSION`
- `CHANGELOG.md`
- `LICENSE`
- `openapi/`, `asyncapi/`, `schemas/`, and `fixtures/`
- the contract documents under `docs/` except `PLAN.md` and `PROGRESS.md`
- `manifest.json`

`manifest.json` has no timestamps and no machine-specific paths:

```json
{
  "name": "huginn-protocol-spec",
  "format": 1,
  "spec_version": "1.0.0-rc.1",
  "generator": "scripts/snapshot.mjs",
  "files": {
    "SPEC_VERSION": "<sha256>",
    "openapi/nest.v1.yaml": "<sha256>"
  }
}
```

Every listed path is relative to the snapshot root and is sorted. The hash is
the lowercase hex SHA-256 of the file bytes.

## Verify a snapshot

```bash
make snapshot-check
```

This builds the snapshot and runs the contract check against it. To verify a
downstream vendored directory:

```bash
make contract-check SPEC_DIR=../nest/spec
```

Or run the script directly:

```bash
node scripts/contract-check.mjs --spec ../nest/spec
```

The check performs, in order:

1. Reads `SPEC_VERSION` and validates the version grammar.
2. If `manifest.json` exists, verifies `spec_version`, every listed file, every
   hash, and that the contract directories contain no unlisted files.
3. Verifies the five version sources (`nest` OpenAPI, `flock` OpenAPI, gateway
   AsyncAPI, and both well-known golden fixtures) match `SPEC_VERSION`.
4. Loads every schema under `schemas/` and validates every golden and invalid
   fixture from `fixtures/manifest.yaml`.
5. Fails if a schema has no fixture.

A directory without `manifest.json` is still checked for versions and fixtures;
the missing-hash case is reported as a note. `--allow-unlisted` permits extra
files inside contract directories for local experiments; do not use it in CI.

## Downstream flow

1. Choose the commit or release tag to implement.
2. Run `make snapshot` in this repository at that commit. For a release, use
   the tagged commit.
3. Vendor `dist/spec-snapshot/` as the downstream `spec/` directory.
4. Record the spec version in the downstream `SPEC_VERSION` and the snapshot
   manifest hash or source commit in the repository.
5. In downstream CI, check out this repository's tooling or vendor the
   `scripts/contract-check.mjs` and `scripts/lib/fixtures.mjs` files and run:

   ```bash
   node scripts/contract-check.mjs --spec spec
   ```

6. Fail the build on any contract-check error. Do not edit the vendored tree to
   make it pass; start the change here instead.

The downstream repository owns its copy of the tooling only to the extent needed
to run the check. The normative files remain the snapshot.

## What the check does not do

- It does not run a server, client, or flock. Wire behavior is verified by the
  implementation's own tests.
- It does not validate OpenAPI or AsyncAPI documents. `make validate` does that
  in this repository before a snapshot is published.
- It does not prove that an implementation honors a fixture. It proves that the
  vendored contract is intact and that the fixtures still match the schemas.
- It does not verify production keys, tokens, or hostnames. Every value in the
  fixtures is test-only.

## Version pinning

A snapshot is valid for exactly one `SPEC_VERSION`. When this repository
publishes a new version, downstream repositories update `spec/`, the recorded
manifest hash, and their `SPEC_VERSION` together. A downstream repository that
carries a modified snapshot has forked the contract and must say so explicitly;
the default is to reject it.
