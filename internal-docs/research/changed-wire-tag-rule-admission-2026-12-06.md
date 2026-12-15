# Wire Contract Rules Admission, 2026-12-06

## Defect

Renaming `json:"order_id"` to `json:"orderId"`, dropping `omitempty`,
changing a field's type or removing a tagged field breaks every client and
stored document that still uses the old shape, and nothing fails to compile.
One version of the code cannot show the change, so the rule compares the code
with a committed snapshot, the wire contract. This is DEVELOP-6655, split from
DEVELOP-6607's changed-struct-tags candidate, whose design record chose a
committed snapshot over reading the merge base through Git: lint results do
not depend on history, shallow clones and archives work, and regenerating the
snapshot is a reviewed acknowledgement of a deliberate break.

## Existing Coverage

No Glippy rule compares code over time. `invalid-struct-tag` checks tag syntax
and `unsupported-marshal` checks encodable types.

## Contract

Four parts deliver it.

- The project contract schema gains `[[wire-types]]`, described in the
  [specification](../../docs/project-contracts.md): per struct type, each
  encoded field's name, tag options and type under each of the `json`,
  `xml`, `yaml`, `toml`, `db`, `bson` and `msgpack` keys. Under `json` the
  fields follow `encoding/json`: untagged exported fields are recorded under
  their Go name, an invalid tag name falls back to the Go name, an untagged
  embedded struct promotes its fields by path, such as `Base.ID`, an embedded
  struct with a tag name is a named field even when its type is unexported,
  and the shallowest or only tagged field of a name wins. Under the other
  keys a field tagged `,inline` contributes its struct's fields by path.
  Options are recorded after dropping those without effect: unknown `json`
  and `xml` options, `omitempty` on a non-pointer struct, and `json`'s
  `string` on anything but a bool, number or string. Wire
  types load through `analysis.contract-files` with the existing limits,
  strict decoding and canonical identity, reach package rules through
  `PackageContext.WireTypes`, survive package-session reloads in the LSP, and
  appear in `glippy config show`.
- `glippy wire [--config=<path>] [directory]` prints that contract for every
  exported, non-generic struct type marked `//glippy:wire`, or carrying a wire
  tag in a package that the `wire-contract-out-of-date` rule's `packages`
  option matches. It loads packages for every `analysis.targets` entry, or
  the base `analysis` selection, records the union, and reads generated
  files but not tests.
  `//glippy:wire` is its own directive kind, not a suppression, and the
  formatter keeps it with its type.
- Each recorded entry is matched to the current shape by key and encoded name
  first, then by key and field, so renaming only a Go field keeps the wire
  shape. The rules compare every file of the package, generated ones
  included, report only in files the lint run targets (generated files
  among them since 2026-12-13), report a field
  declared outside the type's own declaration (as in `type Order api.Order`)
  at the type's name, and do not report a type that is missing only because
  the build selection excludes its file.
- Three rules split the differences:
  - `changed-wire-tag` (correctness): exact breaks only, a removed type, a
    recorded type that is no longer a struct, and a `json` field that was
    removed, is no longer encoded or encodes under another name. Until
    2026-12-13 a type that became generic was also reported as removed;
    the update below compares it by encoded name instead.
  - `changed-wire-type` (suspicious): a changed field type, compared after
    resolving a top-level alias and writing `interface{}` as `any`, changed
    options after normalization, and a renamed or removed field under a key
    other than `json`, whose encoders read tags in their own ways.
  - `wire-contract-out-of-date` (restriction): an encoded field or selected
    type the contract does not record, and a recorded type that is no longer
    marked or matched, with a message that says which.

## Near Misses

Each has a fixture: a Go-only field rename that keeps the encoded name,
`interface{}` recorded and `any` written, unexported fields, `json:"-"`,
generic, alias, unexported and non-struct types marked `//glippy:wire`,
`//glippy:wired`, types of another package in the contract, a generated file
whose recorded type differs, a recorded type declared only in a file another
build target compiles, a type defined per target whose other declaration
differs, a `//go:build ignore` generator in package main that declares a
removed type's name, recorded options that differ only in ineffective
ones, and test files. Positives include a promoted
field renamed through its embedded struct, a field that lost its json tag and
is now encoded under its Go name, a packages-matched type that lost its
last tag, a type that became an alias, renamed fields promoted through embedded `*Box[int]`, `Pair[string, int]`
and `api.Payload`, each reported at the embedded field, and renamed fields of
`type Mirror api.Payload`, of a type whose struct is declared in another
file, and of an alias of another package's type, each reported at the type's
name.

## False-Positive Boundary

Every `changed-wire-tag` report is a break of the project's own snapshot. A
type change can keep the encoded form, such as widening an int within its
range, which is why `changed-wire-type` is suspicious rather than
correctness. A named type nested inside a field type, such as the element
of `[]pkg.Item`, has its own shape compared only when the contract records
it too; otherwise a change inside it is not seen, and moving it to another
package is reported as a type change. Custom
marshalers and xml's attribute and nesting rules are not modeled.

## Frequency And Classification

Neither the application monorepo nor golib has a wire contract or a
`//glippy:wire` marker yet, so a read-only run of the rule over the 263
modules reports nothing. To check the round trip on real code, a copy of
go-settings was given `packages = ["<module>/..."]` and its contract
generated with `glippy wire . > wire.toml`: 5 types and 32 field entries.
With that file in `analysis.contract-files`,
`glippy lint --only=changed-wire-tag,changed-wire-type,wire-contract-out-of-date ./...`
reported nothing; renaming
`json:"stable_id"` to `json:"stable_id_renamed"` on
`DefinitionDescriptor.StableID` produced exactly one `renamed-wire-field` report
at the field.

## Preset

`changed-wire-tag` joins `correctness`: once a project records a type, a
removed type and a removed or renamed `json` field always break that
recorded shape. `changed-wire-type` joins `suspicious`, because some type
and option changes keep the encoding and the other encoders differ in how
they read tags. `wire-contract-out-of-date` joins the opt-in
`restriction` preset, because additions do not break clients; it is the rule
that keeps the snapshot complete.

## Tier, Generated Files, Versions, And Suppressions

The rules are types-tier package rules. They read generated files and,
since 2026-12-13, report in them too, report only in target files, skip
test files and packages with type errors, support Go 1.25 and later, and
honor ordinary suppressions.

## Fix

None: restoring the old shape and regenerating the contract are both valid.

## Compatibility

This adds a rule to the `correctness` preset, which every profile enables,
one to `suspicious`, one to `restriction`, a `glippy wire` command, an
optional `[[wire-types]]` table in contract files and a wire-type count in
`glippy config show`. Projects without wire types or markers see no new diagnostics, and
existing contract snapshots keep their canonical identity, so this is a minor
change.

## Recorded Limitations Revisited, 2026-12-13

DEVELOP-6723 item C16 revisited four recorded gaps. Three are closed
with fixtures and one is a sound boundary.

- Excluded files in the result cache. The wire rules do not compare a
  type that a file excluded by the build selection also declares. The
  persistent native analysis cache keyed those files by path only, so
  editing one alone served a stale result: a cached empty result after
  the other declaration was removed, or a cached finding after one was
  added. This was a correctness defect. When a run has wire types, the
  cache key now includes, per loaded package, the type names its
  excluded files declare. A regression test failed before the change,
  and the whole-run cache already digested those files by content.
- Generated files. The rules compared types in generated files but did
  not report there, so a break in a generated type went unreported. They
  now opt in to generated files, as the sqlc-reading rules do, and a
  package of generated files only still reports a removed type. A
  removed type is reported in the first hand-written target file of the
  package, or in a generated one when there is no other.
- Types that become generic. `changed-wire-tag` reported such a type as
  no longer a non-generic struct, a false positive when every
  instantiation keeps the encoded shape. Encoded names cannot depend on
  a type argument, because a type parameter cannot be embedded, so the
  rules now compare names and report removals and renames. In a
  generic type only, they skip the type and options of a field whose
  type holds a type parameter anywhere, including inside struct,
  function and interface literals, and removals under a key where a
  field tagged `,inline` holds one. Non-generic types are compared as
  before, which fixtures for `any`, `map[string]any` and an inlined
  `map[string]any` confirm.
  `wire-contract-out-of-date` reports that the type is now generic and
  the contract records only non-generic types, since `glippy wire` drops
  it. Near misses cover
  fields of type `T`, `[]T`, `map[string]T`, `Box[T]`,
  `struct{ V T }`, a promoted `Box[T]` field and an inlined `T`;
  positives cover a renamed and a removed field, and changed
  `string` and `Box[int]` types.
- Nested named types are a sound boundary. A contract records each field
  type as a name, and a nested type's own shape is protected only when
  the contract records that type too, which a fixture shows: a renamed
  field of a recorded `Line` nested as `[]Line` is reported at `Line`,
  and an unrecorded nested `Meta` is not. This is the selection boundary
  every unmarked type already has, and it reports nothing false. Moving
  a nested type to another package changes the Go type, which
  `changed-wire-type` reports in the suspicious preset like any type
  change that may keep the encoding.

### Compatibility

Reporting in generated files is a minor-release change: a project with a
wire contract can gain `changed-wire-tag` findings, which the `default`
profile enables, in generated files. Comparing types that became
generic by encoded name removes false positives and is patch-eligible
on its own.
The new findings need a wire contract, and no project in the 263-module
survey above has one or a `//glippy:wire` marker, so existing users see
no new diagnostics; a project that adopts contracts sees only real
breaks of its own snapshot. To migrate, regenerate the contract with
`glippy wire` to accept a deliberate change, record existing findings in
a baseline, or turn the rules off for generated paths with a
`[[lint.overrides]]` entry.
