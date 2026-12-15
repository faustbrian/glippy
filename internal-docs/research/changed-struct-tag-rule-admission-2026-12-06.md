# Changed Struct Tag Rule Design, 2026-12-06

## Candidate

DEVELOP-6607 proposed a rule for `json`, `db`, `xml`, `yaml` and similar
tag changes on API or persisted types: renaming `json:"order_id"` to
`json:"orderId"`, dropping `omitempty`, or removing a field breaks every
client and stored document that uses the old name, and nothing fails to
compile.

## Decision

Split into its own issue. One version of the code cannot show a change, and
Glippy has no way for a rule to read an earlier version:

- `--new-from=<ref>` (`internal/changed`) resolves which lines changed
  since a merge base, so findings can be filtered to changed code, but rules
  only ever see the current sources.
- Baselines (`internal/baseline`) are waivers for existing findings, keyed
  by a source fingerprint. They record no facts about the code.
- Project semantic contracts (`internal/contracts`,
  [specification](../../docs/project-contracts.md)) are versioned TOML files
  that a project commits and selects with `analysis.contract-files`, and
  that rules read. They hold hand-written API facts, not generated
  snapshots, but their loading, limits and canonical identities are the
  closest fit, and the design below builds on them.

## Design

A wire contract is a committed, generated snapshot of the encoded shape of
the types a project marks as persisted or API types:

1. Selection. A type is in the contract when its declaration carries a
   `//glippy:wire` directive, or its package matches a configured
   `wire-packages` pattern. Only exported fields with an encoding tag are
   recorded.
2. Snapshot. A new command, such as `glippy wire --write`, records, per
   type, each
   encoder key (`json`, `xml`, `yaml`, `toml`, `db`, `bson`, `msgpack`)
   with the encoded name, the options that change the encoding
   (`omitempty`, `omitzero`, `string`, `attr`, `inline`), and the field's
   type as written. It is sorted and deterministic, and is a new kind of
   contract file selected through `analysis.contract-files`.
3. Rule. `changed-wire-tag` compares the current types with the snapshot
   and reports, at the field, a removed or renamed encoded name, a changed
   encoding option, a changed field type, and a removed type. Additions are
   compatible and are only reported as a stale snapshot, so the snapshot
   must be regenerated in the same change that adds them.
4. Accepting a break. Regenerating the snapshot is the explicit
   acknowledgement, and it shows up in review as a diff of the contract
   file, the same way Glippy's own release goldens in
   `testdata/contracts/v1` do.

## Why Not Read Git

Reading the merge-base version of each file through Git would avoid the
snapshot, but it makes lint results depend on repository history, fails in
shallow CI clones and source archives, and cannot tell a deliberate,
already-released rename from an accidental one. A committed snapshot is
reviewable, works without Git and records the decision.

## Outcome

No rule is added in DEVELOP-6607. The design is filed as DEVELOP-6655
under DEVELOP-6600.

## Wire Contract Gaps Closed, 2026-12-13

DEVELOP-6723 item C16 closed three gaps that the DEVELOP-6655
admission record listed. The persistent result cache now keys the type
names that build-excluded files declare, so editing such a file alone no
longer serves a stale result. The rules now report breaks in generated
files. A recorded type that becomes generic is compared by encoded name
instead of being reported as removed. Nested named types remain a sound
boundary: their shape is compared only when the contract records them.
The
[admission record](changed-wire-tag-rule-admission-2026-12-06.md)
holds the evidence.
