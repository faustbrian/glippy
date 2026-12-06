# Changed Wire Tag Rule Admission, 2026-12-06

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

Three parts deliver it.

- The project contract schema gains `[[wire-types]]`, described in the
  [specification](../spec/project-contracts.md): per struct type, each
  exported field's encoded name, tag options and type under each of the
  `json`, `xml`, `yaml`, `toml`, `db`, `bson` and `msgpack` keys. Wire types
  load through `analysis.contract-files` with the existing limits, strict
  decoding and canonical identity, and reach package rules through
  `PackageContext.WireTypes`.
- `glippy wire [--config=<path>] [directory]` prints that contract for every
  exported, non-generic struct type marked `//glippy:wire`, or declared in a
  package that the rule's `packages` option matches. `//glippy:wire` is its
  own directive kind, not a suppression, and the formatter keeps it with its
  type.
- `changed-wire-tag`, a package rule, reports for each contracted type in
  the analyzed package a removed type, a type that is no longer a marked
  struct, a removed field, a field no longer encoded under a recorded key, a
  renamed encoded name, changed options and a changed type, and reports a
  tagged field or a selected type that the contract does not record. Each has
  its own message key.

## Near Misses

Each has a fixture: unexported fields, `json:"-"`, untagged fields, an
unrecorded type outside the selection, generic, alias, unexported and
non-struct types marked `//glippy:wire`, `//glippy:wired`, types of another
package in the contract, and test files.

## False-Positive Boundary

Every report is a difference from the project's own snapshot, so it is either
a break or a stale contract. Moving a named field type to another package
changes its recorded type string even when the encoding is unchanged; that is
reported and accepted by regenerating. Untagged exported fields, which
`encoding/json` writes under their Go name, promoted fields and custom
marshalers are not recorded.

## Frequency And Classification

Neither the application monorepo nor golib has a wire contract or a
`//glippy:wire` marker yet, so a read-only run of the rule over the 263
modules reports nothing. To check the round trip on real code, a copy of
go-settings was given `packages = ["<module>/..."]` and its contract
generated with `glippy wire . > wire.toml`: 5 types and 32 field entries.
With that file in `analysis.contract-files`,
`glippy lint --only=changed-wire-tag ./...` reported nothing; renaming
`json:"stable_id"` to `json:"stable_id_renamed"` on
`DefinitionDescriptor.StableID` produced exactly one `renamed-wire-field` report
at the field.

## Preset

The rule joins the `correctness` preset. It does nothing until a project
records wire types or marks a type, and from then on every report is either a
break of a recorded encoded shape or a contract that no longer matches the
code, which the project must regenerate deliberately.

## Tier, Generated Files, Versions, And Suppressions

The rule is a types-tier package rule. It skips generated files, test files
and packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None: restoring the old shape and regenerating the contract are both valid.

## Compatibility

This adds a rule to the `correctness` preset, which every profile enables, a
`glippy wire` command and an optional `[[wire-types]]` table in contract
files. Projects without wire types or markers see no new diagnostics, and
existing contract snapshots keep their canonical identity, so this is a minor
change.
