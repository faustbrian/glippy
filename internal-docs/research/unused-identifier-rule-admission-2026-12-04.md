# Unused Identifier Rule Admission, 2026-12-04

## Defect

An unexported declaration that nothing uses is dead code:

```go
func parse(raw string) int { return len(raw) }

func legacyParse(raw string) int { return 0 }

func Run(raw string) int { return parse(raw) }
```

`legacyParse` still has to be read, compiled, and kept consistent with the
code around it, and it often marks a missed call or a half-finished refactor.
This is the first rule of the dead-code work in DEVELOP-6496, and it is meant
to let the application codebase drop Staticcheck's `unused` (U1000) from its
golangci floor once Glippy runs in CI.

## Existing Coverage

The compiler reports unused imports and local variables only. Glippy's local
dead-code rules, `unreachable-code`, `ineffective-assignment`, `empty-branch`,
`self-assignment`, the `redundant-*` rules, the condition rules,
`unused-result`, and unused suppression reporting, all work inside one
function and never ask whether a declaration has any use. No Glippy rule
covers it. Staticcheck U1000 does, and this rule follows its semantics.

## Contract

The rule builds a use graph over one package, rooted at what the package
exposes, and reports every unexported function, method, type, struct field,
constant, package variable, local constant, and local type the root does not
reach. It follows Staticcheck U1000's default mode:

- exported package-level functions, types, variables, and constants are used,
  as are `init`, `main` in a `main` package, functions named `_`, functions
  exported to cgo, and objects named by a `go:linkname` directive;
- a used named type uses its exported methods, and its methods that implement
  any interface type written in the package, including those reached through
  embedded fields;
- interface methods and embedded interfaces are always used, so sum-type
  marker methods are not reported;
- reading or writing a field uses it, an unkeyed composite literal uses every
  field, converting between two struct types links their fields, and a
  conversion to or from `unsafe.Pointer` or a `structs.HostLayout` field uses
  every field;
- exported fields, fields of a go vet `noCopy` sentinel type, and embedded
  fields that carry exported fields or methods are used;
- reading a variable uses it; writing one does not, except a package variable
  declared in a test file, which is a benchmark sink;
- one used constant keeps every constant in its group, a run of specs without
  a blank line between them;
- local variables, parameters, results, and type parameters are always used;
- declarations in generated files are used; and
- a field or local declaration whose owner is itself unused is not reported
  separately.

Tests count. When the load includes tests, the package's in-package test
variant type-checks its files together with its `_test.go` files, so a helper
used only by a test is not reported. Declarations in test files are reported
against those files, and the external test package is analyzed on its own.

## Engine Change

A package rule previously saw only the variant that owns its files, which for
non-test files is the plain package without its tests. `PackageContext` now
offers `TestVariant`, a read-only view of the in-package test variant when the
load included tests. Findings still target only the files the package owns.
The view reuses the loaded package, so it adds no loading work, and the native
cache key already covers every loaded package.

## Near Misses

These do not report, and each has a fixture: methods implementing a package
interface, sum-type interface methods, exported methods of a returned
unexported type, a constant group with one used member, keyed and unkeyed
composite literals, a `noCopy` field, struct conversions, `unsafe.Pointer`
conversions, a `structs.HostLayout` struct, an embedded struct with exported
fields, `init`, `_` declarations, `go:linkname`, generic types, closures,
helpers used only by tests, a sink variable declared in a test file, and a
declaration reached only from a generated file.

## False-Positive Boundary

Code reached only through reflection, assembly, or a `go:linkname` directive
in another package is reported, as it is by Staticcheck; such code needs a
reasoned suppression. Methods of generic interfaces count as implemented when
their names match, which can hide a report Staticcheck makes but never adds
one. A cgo `//export` doc comment counts as a use, a divergence from
Staticcheck that only removes reports. As in Staticcheck, any function or
method named `init` counts as used.

The rule does not read `//nolint:unused` comments. A `//lint:ignore U1000`
comment suppresses the rule's diagnostic like a Glippy suppression. Either
hides one diagnostic; unlike a Staticcheck ignore, it does
not make the suppressed declaration a root, so what only that declaration
uses is still reported and needs its own suppression. Code used only in files
that the current build tags exclude is reported by both tools.

## Preset

Dead code is a maintainability problem, not incorrect behavior, and adding a
rule to the default `correctness` preset is an adoption-affecting change under
the [compatibility policy](../../docs/compatibility-policy.md). A curated profile is not
a good home either: package-wide unused reports would flood the recommended,
strict, and pedantic profiles in code that has never run U1000. The rule is
admitted to the `restriction` preset, which is enabled rule by rule, so the
external application codebase selects it by ID when it replaces U1000.

## Tier, Generated Files, Versions, And Suppressions

The rule is a package rule at the types tier. Generated files are not report
targets, but their declarations are graph roots. It skips packages with type
errors, and when the in-package test variant has type errors it reports
nothing for the plain package rather than guess. It supports Go 1.25 and
later and honors ordinary suppressions.

## Fix

No fix is offered. Removing a declaration can drop an initializer's side
effects and is often only part of the intended cleanup.

## Frequency, Cost, And Dogfood

Parity was measured against Staticcheck v0.8.1 U1000 with tests enabled,
built against the same `golang.org/x/tools` as Glippy, on every module under
the application codebase's `apps` directory and every module under `golib`.
The rule and Staticcheck report exactly the same positions on all of them.
The ten applications have no hits from either tool, as expected while U1000
runs in their CI. Of the 139 `golib` modules, eight have hits, 21 in total,
each reported identically by both tools:

| Module | Hits | Notes |
| --- | ---: | --- |
| `glippy` | 4 | three unused helpers and an unused marker field |
| `go-identity/otp` | 2 | test helpers |
| `go-identity/postgres` | 6 | staged phases used only by tagged integration tests, an unused test type and field |
| `go-migrations` | 1 | an unused constant |
| `go-oauth-server/postgres` | 1 | an unused helper |
| `go-organization` | 1 | a test helper |
| `go-organization/postgres` | 1 | an example helper |
| `go-sso/postgres` | 5 | superseded wrappers and a recovery helper with no caller |

Each hit is dead code rather than a defect: the wrappers in `go-sso` have
replacements that the live paths call, and the `go-identity` phases are
deliberately dormant and exercised by tagged integration tests. No follow-up
defect was filed, and no code was removed.

The fixtures were also checked against Staticcheck: the positive fixture
reports the same nine positions, and the near-miss fixture reports nothing
in either tool.

Each package walks its syntax once and its named types' method sets once per
interface written in the package, with no extra loading. The focused
benchmark is `BenchmarkUnusedIdentifierPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change. The new
`PackageContext.TestVariant` accessor is additive.
