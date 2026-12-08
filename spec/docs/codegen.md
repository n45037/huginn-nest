# Code generation

Status: tooling. The JSON Schemas under `schemas/` are normative. Generated
types are a structural convenience for Go and Rust implementations; they do not
replace schema validation.

## Commands

```bash
make codegen        # write dist/codegen/{go,rust}
make codegen-check  # regenerate, compare with dist/codegen, compile, run tests
```

`make codegen` requires Node.js and the pinned npm toolchain.
`make codegen-check` additionally requires a Go toolchain and Cargo. Generated
output lives under `dist/`, which is gitignored; it is not a committed source of
truth.

## Output

```text
dist/codegen/
  go/
    go.mod
    huginnwire/types_gen.go
  rust/
    Cargo.toml
    src/lib.rs
    tests/fixtures.rs
  README.md
```

- Go: package `huginnwire`, standard library only. Fields use `json` tags and
  optional fields are pointers or nilable slices/maps with `omitempty`.
- Rust: crate `huginn-wire` with `serde` and `serde_json`. Fields use
  `Option<T>` for optional or nullable values. Optional fields get
  `#[serde(default, skip_serializing_if = "Option::is_none")]`; required
  nullable fields stay `Option<T>` without skipping so `null` is preserved.
- Rust `tests/fixtures.rs` deserializes every golden fixture from
  `fixtures/manifest.yaml` into the generated type for its schema. This catches
  required/optional drift between the schemas and the fixtures.

## Supported schema subset

| Construct | Codegen behavior |
|---|---|
| `type: object` with `properties` | named struct |
| `required` | required field; otherwise optional |
| `type: [T, "null"]` | nullable / `Option<T>` |
| `$ref` to a file schema | named type reference |
| `allOf` | deep merge of properties and required fields |
| `oneOf` with one object branch plus null | nullable object |
| `oneOf` with several object branches | merged object (union of fields) |
| `oneOf` with several const/enum branches | unsupported; fails loudly |
| `anyOf` and `if`/`then`/`else` | constraints only; ignored for shape |
| `type: array` with `items` | `[]T` / `Vec<T>` |
| `additionalProperties: true` | `map[string]any` / `BTreeMap<String, Value>` |
| `additionalProperties: {type: boolean}` | `map[string]bool` / `BTreeMap<String, bool>` |
| `string`, `integer`, `number`, `boolean` | `string`/`int64`/`float64`/`bool`, `String`/`i64`/`f64`/`bool` |
| root scalar or map schema | named alias |
| `const`, `enum`, `pattern`, lengths | not encoded; the schema remains the check |

An unsupported construct fails generation with the file and JSON Pointer
location. Do not weaken the generator silently; extend it and add a schema case
that exercises the new behavior.

## Naming

- Root type names come from the schema `title`.
- Nested inline objects use the parent type name plus the PascalCase property
  path, for example `WellKnownDocumentApi` and `GatewayVoiceSignalDCandidate`.
- Go field names are exported with common initialisms (`ID`, `URL`, `API`,
  `SDP`, `ICE`, `TLS`-style acronyms). Rust field names keep the wire name and
  use raw identifiers for keywords such as `r#type`.
- JSON names always match the schema property names exactly.

## Limitations

- Generated types do not enforce `pattern`, `format`, `minLength`, `maxLength`,
  `minimum`, `maximum`, `enum`, `const`, or conditional requirements.
- Unknown JSON fields are ignored by both languages, matching the protocol rule
  that additive fields must not break old implementations.
- String enums are represented as strings so an additive value from a newer
  peer still deserializes.
- `anyOf`/`if`/`then` conditions that add an entirely new property are merged
  as optional fields; a condition that changes the type of an existing field is
  not representable and must be redesigned or handled by validation.

## Downstream use

Downstream repositories may run `make codegen` against their vendored snapshot
and copy the output, or generate locally in their build. If generated output is
committed downstream, keep the generated AGPL header and record that the file is
generated. Protocol changes still start in this repository.
