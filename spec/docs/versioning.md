# Versioning and releases

Status: normative process. This document defines how the Huginn protocol is
versioned, tagged, released, and deprecated. `docs/compatibility.md` records
which implementations have adopted which version.

## Spec versions

The protocol uses `MAJOR.MINOR.PATCH` semantic versions, with an optional
prerelease suffix for drafts:

```text
1.0.0-draft
1.1.0
2.0.0
```

`SPEC_VERSION` at the repository root is authoritative. The same value MUST
appear in:

- `openapi/nest.v1.yaml` (`info.version`)
- `openapi/flock.v1.yaml` (`info.version`)
- `asyncapi/gateway.v1.yaml` (`info.version`)
- `fixtures/golden/nest/well-known.json` (`spec_version`)
- `fixtures/golden/flock/well-known.json` (`spec_version`)

`make lint` enforces the match and validates the version grammar.

### What changes a version

| Change | Version impact |
|---|---|
| Documentation, fixtures, or tooling only | patch |
| Additive field, endpoint, opcode, event, permission bit, error code, or ID prefix | minor |
| Removal, rename, type change, or changed meaning of an existing value | major |
| New nest or flock API surface that cannot be ignored by old peers | major |

v1 is additive-only. Any change that would break an existing v1 client or
server requires a v2 document, a migration guide, and a new major version. A
new optional field is a minor change even when the schema does not list it as
required.

### Drafts and release candidates

A prerelease version may change between commits. Drafts and release candidates
are not stable compatibility guarantees; downstream repositories that vendor one
MUST pin the exact commit and record that commit and the snapshot manifest hash
alongside `SPEC_VERSION`.

- `1.0.0-draft` was the P01 draft. Its tag is an immutable historical snapshot.
- `1.0.0-rc.1` is the first release candidate covering P02–P07. It remains an
  immutable historical snapshot.
- `1.0.0-rc.2` adds the `POST /api/v1/channels/{channel_id}/typing` trigger for
  the existing `typing.start` dispatch. It is the current snapshot downstream
  repositories should vendor.
- A further defect found during RC validation produces `1.0.0-rc.3`; an RC tag
  is never moved or reused.
- `1.0.0` is cut only after the three implementations vendor RC.2 and pass the
  contract check. See [Adoption](adoption.md).

The `spec-v1.0.0-draft` tag is an immutable P01 snapshot. Do not move it, delete
it, or reuse the identifier.

## Tags

Release tags use `spec-v<SPEC_VERSION>`:

```text
spec-v1.0.0-rc.1
spec-v1.0.0-rc.2
spec-v1.1.0
spec-v2.0.0
```

Rules:

- A tag is created only from a reviewed commit on `main`.
- A released tag, including an RC tag, is immutable. Never move, force-update,
  or delete one.
- A correction ships as a new patch or RC version and a new tag.
- `SPEC_VERSION` and every version source MUST match the tag before tagging.
- A tag whose version does not match `SPEC_VERSION` is invalid.
- The stable `1.0.0` tag requires the P09 adoption gate: all three
  implementations have vendored `1.0.0-rc.2`, recorded its manifest hash and
  source commit, and pass the contract check.

## Changelog

`CHANGELOG.md` follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Every wire-affecting change is recorded under `## [Unreleased]` while the work
is in progress. A release promotes the relevant entries to
`## [<version>] - <date>`.

Each entry states whether the change is additive, breaking, or a draft-only
refinement, and links the compatibility note when one is needed. A release
without a changelog section fails `make release-check`.

## Release checklist

Run from a clean checkout of `main`:

1. Confirm the semantic version and update `SPEC_VERSION`.
2. Update `info.version` in both OpenAPI documents and the gateway AsyncAPI
   document.
3. Update the `spec_version` fields in both well-known golden fixtures.
4. Promote the `Unreleased` changelog entries to the version section.
5. Update `docs/compatibility.md` with the released version and any
   implementation status.
6. Run `make check`, `make codegen-check`, and `make snapshot-check`.
7. Run `make release-check`; it verifies versions, changelog, and tag absence.
8. Commit the release changes.
9. Run `make release` on the clean commit. It re-runs the checks and creates the
   annotated `spec-v<version>` tag.
10. Push the commit and tag, then publish the changelog entry.

`make release` refuses a dirty tree, an existing tag, and any version mismatch.
It does not push automatically.

## Deprecation

- A deprecated field, endpoint, opcode, event, or error code remains functional
  for at least two minor releases and twelve months, whichever is longer.
- Deprecation is documented in `CHANGELOG.md`, the relevant document, and the
  schema description. The wire behavior does not change until removal is
  allowed by a major version.
- v1 never removes a deprecated item. Removal happens only in v2.
- Clients MUST tolerate deprecated and unknown values during the deprecation
  window.

## Downstream pinning

Implementations consume a pinned snapshot, not a floating branch:

1. Vendor the snapshot produced by `make snapshot` under `spec/`, or vendor the
   exact commit.
2. Record the spec version in the downstream `SPEC_VERSION`.
3. Record the snapshot manifest hash or commit SHA in the downstream repository.
4. Run `make contract-check SPEC_DIR=<path-to-vendored-spec>` in CI.

A downstream repository that has modified its vendored `spec/` tree has forked
the contract. It must either restore the snapshot or propose the change here
first. Protocol changes always start in this repository.

## Verification

- `make release-check`
- `make check`
- `make codegen-check`
- `make snapshot-check`
- `git tag -l`
