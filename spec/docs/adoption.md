# Downstream adoption

Status: normative hand-off. This document tells `huginn-nest`, `huginn-flock`,
and `huginn-client` how to vendor a release-candidate or stable snapshot and
prove it is unmodified. It does not change those repositories.

## 1. What to vendor

Vendor the **entire snapshot directory**, not a hand-picked copy of `openapi/`,
`asyncapi/`, `schemas/`, and `fixtures/`. A snapshot contains:

- `SPEC_VERSION`
- `CHANGELOG.md`
- `LICENSE`
- `openapi/`, `asyncapi/`, `schemas/`, and `fixtures/`
- the contract documents under `docs/`, except `PLAN.md` and `PROGRESS.md`
- `manifest.json`, with a SHA-256 for every file

The current release candidate is `1.0.0-rc.2` (`spec-v1.0.0-rc.2`). The
earlier `1.0.0-rc.1` tag remains an immutable historical candidate; the
`spec-v1.0.0-draft` tag is only the P01 fragment and MUST NOT be vendored.

## 2. Build and vendor

In `huginn-protocol`, check out the release tag and build the snapshot:

```bash
git checkout spec-v1.0.0-rc.2
make snapshot
```

Copy `dist/spec-snapshot/` into the downstream `spec/` directory. Keep
`manifest.json` and the docs; do not run a sync script that copies only the
contract directories.

Record, in the downstream repository:

- the contents of `spec/SPEC_VERSION`;
- the source tag and commit SHA;
- the SHA-256 of `spec/manifest.json` itself.

A downstream repository MAY record these in `spec/README.md`, a
`SPEC_SOURCE` file, or its own documentation. The manifest hashes cover the
contract files; the manifest hash covers the manifest.

## 3. Contract check in CI

The checker lives in `huginn-protocol`. A downstream CI job can check out the
same tag and run it against the vendored copy:

```yaml
- uses: actions/checkout@v4
  with:
    repository: n45037/huginn-protocol
    ref: spec-v1.0.0-rc.2
    path: protocol
- uses: actions/setup-node@v4
  with:
    node-version: 22
- run: cd protocol && npm ci
- run: cd protocol && node scripts/contract-check.mjs --spec ../spec
```

Alternatively, vendor `scripts/contract-check.mjs`, `scripts/lib/fixtures.mjs`,
and the protocol `package.json`/`package-lock.json`, and run the same command
from the downstream repository. The checker requires Node.js and the pinned npm
dependencies.

A passing check proves:

- every file listed in `manifest.json` exists and has the recorded hash;
- no unlisted files were added under the contract directories;
- `SPEC_VERSION` matches all five version sources;
- every schema has at least one fixture;
- every golden fixture validates and every invalid fixture fails.

It does not prove the implementation is correct. It proves the vendored
contract is intact.

## 4. Current downstream baseline

The protocol repository does not edit downstream code. As of 2026-12-08, the
following baseline differences are known and must be resolved by the owning
repository before it reports the RC as adopted.

| Repository | Known baseline gaps |
|---|---|
| `huginn-nest` | `spec/` is a placeholder; `SPEC_VERSION=unreleased`; serves `/.well-known/huginn-nest.json` instead of `/.well-known/huginn`; well-known and `/api/v1/nest` shapes are provisional flat documents; error envelope is not `{error:{code,message,details,request_id}}`; `sync-spec` copies only contract directories. |
| `huginn-flock` | `spec/` is a placeholder; `SPEC_VERSION=unreleased`; well-known document uses `name`/`api_version` instead of `flock`/`spec_version`/`api`; error envelope is not the shared envelope; `sync-spec` copies only contract directories. |
| `huginn-client` | No `spec/`, no `SPEC_VERSION`, no build or CI yet. C01 must vendor the snapshot and add the contract check. |

These are observations, not protocol changes. The downstream repository records
and fixes them in its own chunks; protocol changes still start here.

## 5. Generated types

Generated Go and Rust types are optional structural aids:

```bash
make codegen
```

They are written to `dist/codegen/` and are not committed here. A downstream
repository may generate them from its pinned snapshot, consume them as a build
artifact, or use hand-written types. The JSON Schemas remain normative.

## 6. Stable release gate

`1.0.0` is not cut until:

1. `huginn-nest` vendors `1.0.0-rc.2`, records its source, and passes the
   contract check.
2. `huginn-flock` does the same.
3. `huginn-client` does the same, or the compatibility matrix records an
   explicit approved exception.
4. No downstream report requires a wire change. If one does, the protocol is
   fixed and `1.0.0-rc.3` is published; `rc.2` is never moved.

The compatibility matrix in [`compatibility.md`](compatibility.md) is the
authoritative adoption tracker.
