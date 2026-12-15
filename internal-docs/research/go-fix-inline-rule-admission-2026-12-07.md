# Go Fix Inline Rule Admission, 2026-12-07

## Decision

Admit the golang.org/x/tools `inline` analyzer as the migration rule
`go-fix-inline`. A `//go:fix inline` directive on a function, constant or
type alias asks every caller to replace the use with the symbol's body or
value, usually because it forwards to a replacement. golangci-lint's `govet`
runs the analyzer with `enable-all`; plain `go vet` does not. Part of
DEVELOP-6744.

## Boundary

The rule runs the upstream analyzer pinned by Glippy's golang.org/x/tools
version, with three adapter changes:

- every diagnostic gets the message key `go-fix-inline` and its first
  suggested fix the stable message the adapter maps, because upstream
  messages embed the symbol's name;
- a fix whose edits reach another file is dropped and the diagnostic is
  kept, because Glippy fixes edit one file;
- the upstream flags are left at their defaults, so an inlining that needs a
  `var` declaration for its arguments is refused, and the flag set is
  removed so the analyzer holds no shared flag state.

Facts carry `//go:fix inline` across packages. A dependency runs the
analyzer only when its source contains `//go:fix inline`, the directive
whose facts the analyzer exports, which keeps the cost on dependency-heavy
modules small. The fix is a suggestion: inlining is the directive's intent,
but it rewrites the call site.

## Fixtures

A two-package module marks a function, a constant and a type alias in one
package and a local function in the other. Uses of all four are reported and
each fix's edits produce the replacement: `dep.Old(1)` becomes
`dep.New(1)`, `dep.OldLimit` becomes `dep.NewLimit`, `dep.OldName` becomes
`dep.NewName`, and the local call is replaced by its body. Calls of unmarked
functions are not reported, and nothing is reported in the marking package.

## Frequency And Classification

A read-only run of `glippy check -W go-fix-inline --reporter=short ./...`
over the external application codebase's applications and the reusable
`go-*` modules (258 modules; 7 did not load because their local
dependencies are out of step) found 8 reports, all in two modules and all
the same migration: `reflect.Ptr`, which Go 1.18 replaced with
`reflect.Pointer` and now marks `//go:fix inline`. Each is a correct,
mechanical update with no behavior change, which is what the rule is for.
None is a defect.

## Preset

`migration`, beside `modernize`: the rule asks for a mechanical update, not
a correctness fix.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and analyzer facts. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Compatibility

A new rule in the `migration` preset. Projects that select that preset may
see new suggestions where they use deprecated `//go:fix inline` symbols.
This is a minor change.
