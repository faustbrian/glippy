# Dot Import Rule Admission, 2026-12-06

## Convention

A dot import puts every exported name of a package into the file's
scope, so a reader cannot tell whether `Quux` is declared in this
package or in an imported one. Go Code Review Comments allows `import .`
only in a test that cannot be part of the package under test because of
an import cycle. Staticcheck reports other dot imports as ST1001 and
enables it by default, with a `dot_import_whitelist` setting for
packages meant to be dot-imported, such as code-generation DSLs.

This is part of finishing Staticcheck parity for DEVELOP-6525. The
earlier parity table left ST1001 out of scope as noise, which the preset
policy does not allow: a correct but noisy rule belongs in the opt-in
`restriction` preset.

## Existing Coverage

No Glippy rule reports dot imports.

## Contract

The syntax rule reports every `import . "path"` in a file whose name
does not end in `_test.go`, with "should not use dot imports", unless the
path is listed in the `allowed-imports` option. The option's default is
Staticcheck's default `dot_import_whitelist`: `simd/archsimd` and the avo
`build`, `operand` and `reg` packages. Every `_test.go` file is skipped,
internal tests included, as Staticcheck skips them.

## Near Misses

The catalog fixture adapts Staticcheck's CheckDotImports fixture, whose
dot import of fmt is reported and whose test-file copy is not, and adds a
default-allowed `simd/archsimd`, a named import, a second dot import, a
custom `allowed-imports` list and a generated file.

## Parity With Staticcheck

Covered. The rule reports the same imports as ST1001 for the same
allow-list. `staticcheckparity config` now maps `dot_import_whitelist`
to `allowed-imports`; a subdirectory with a different list where the
rule is on is reported as not migrated, because rule options apply to
the whole module.

## Preset

`restriction`. Some code bases use dot imports deliberately, for
example for a DSL, and an allow-list entry or a suppression is a
judgement for each project.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on files. It skips generated files, supports Go 1.25 and
later, and honours ordinary suppressions and `//lint:ignore ST1001`.

## Fix

None. Qualifying the imported names means finding every use.

## Frequency, Cost, And Dogfood

A read-only run over the 10 mono applications (mono at ae64a43e27) and the
93 golib `go-*` modules found no reports, so the rule is preventive. Each
file costs one pass over its imports.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release. Migrated
Staticcheck configurations enable it, as Staticcheck enables ST1001 by
default.
