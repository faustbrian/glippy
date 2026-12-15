# Local Module Replace Rule Admission, 2026-12-06

## Problem

A `replace` directive that points a module at a local directory, such as
`replace github.com/faustbrian/go-x => ../go-x`, builds on a workstation that
has the sibling checkout and fails in a container build or CI job that does
not, often only after merge. We work across many golib modules side by
side, so this is easy to commit by accident; `go.work` is the local-only
alternative. This is the candidate added to DEVELOP-6627 in its comment on
2026-12-05.

## Existing Coverage

The policy rules check `go.mod` requirements through gomodguard, not replace
targets. No rule reads replace directives.

## Contract

The analysis now gives package rules, through `PackageContext.Build`, the
package's module path and the imports whose module the go command replaced
with a local directory, that is, a replacement without a version. These
facts are part of the package's cache identity.

The rule `local-module-replace` reports, once per package and replaced
module, the first import in a file that is not a test of a package from such
a module, unless the analyzed package's module is listed in the
`allowed-modules` option.

## Decisions

- The rule reports at an import, because a finding needs a Go source
  position; a replaced module that nothing imports is not reported.
- The go command reports replacements from `go.work` the same way as those
  from `go.mod`. Running the analysis with `GOWORK=off` checks only the
  committed `go.mod` files.
- A replace that points inside the same repository, such as an examples
  module next to the module it ships or a monorepo module next to its
  consumer, builds wherever the repository is checked out. `allowed-modules`
  lists the consuming modules.
- A replacement with a version, such as a fork, is not local and is not
  reported.
- Test files are excluded.

## Sources

- Go modules reference, `replace` directive: a directory replacement must
  exist on disk where the module is built.
- Go modules reference, workspaces: `go.work` is the way to develop several
  modules together without editing `go.mod`.

## Fixture

`internal/rulecatalog/package_build_rules_test.go`.

Positives: an import from a module replaced with `./local` and one replaced
with `../sibling`, each reported once although a second package of the
first module and a second file import it too.

Near misses: the same module listed in `allowed-modules`, the standard
library, and a replaced import in a `_test.go` file. An internal test covers
a replacement with a version, a module without a replacement, and the order
of replacements.

## Fix

No fix is offered. Requiring a published version and moving the local
development setup to `go.work` are the usual fix, but the version to require
is the module owner's decision.

## False-Positive Boundary

A report is wrong for a replace inside the same repository and for a
`go.work` replace when the analysis runs in workspace mode. Both are why the
rule is opt-in and has `allowed-modules`.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. No committed `go.mod` there has a directory
replace. The rule is preventive.

## Preset

The rule joins `restriction`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
