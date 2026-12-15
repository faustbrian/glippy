# Discarded Pure Result Rule Admission, 2026-12-04

## Defect

A pure function has no side effects; its result is its only effect. A call
statement that discards that result does nothing:

```go
strings.TrimSpace(name) // name is unchanged
```

The result was usually meant to be assigned, as in
`name = strings.TrimSpace(name)`. This is SA4017 from DEVELOP-6521, and it is
the first consumer of the purity facts from DEVELOP-6518.

## Existing Coverage

`unused-result`, the adapted vet `unusedresult` analyzer, reports call
statements for a fixed catalog: `fmt.Sprintf`, `errors.New`, a list of
`maps`, `slices` and `context` functions, and `String` or `Error` methods.
`must-use-result` reports results that a project contract marks as required.
Neither knows whether an arbitrary function, such as `strings.TrimSpace` or a
project helper, has side effects.

## Contract

The rule reports a call statement, including a parenthesized one, when the
call is statically resolved, passes no function value, and its callee is
pure according to the purity facts described in
`internal-docs/research/purity-facts-2026-12-04.md`. Those facts cover the selected
modules' own functions and methods, including other packages of the same
module, and use a standard-library table generated from Staticcheck.

Calls that `unused-result` reports are left to it; that rule is in the
default `correctness` preset, so with it disabled those calls are not
reported. A call statement that `discarded-error` or `must-use-result` also
reports, such as a pure `time.Parse(layout, s)` whose error is dropped, is
reported only by that more specific rule, so a statement is reported once. Functions in `_test.go` files that take a `*testing.B` are
skipped, as Staticcheck skips them, because benchmarks call pure functions
to measure them. Staticcheck's own fixture for SA4017 is adapted as the
first positive and near-miss set and gives the same results.

Run over this rule's fixture, Staticcheck v0.8.1 reports the same calls
plus two kinds that this rule leaves out on purpose: calls that
`unused-result` already reports, and `strings.Map` with a function-value
argument, which purity treats as having side effects because the function
value may have them. Neither reports values assigned to blank.

## Near Misses

These do not report, and each has a fixture: results that are used or
partially extracted, impure functions that write a global or print, stubs
that return a constant or nil, functions without results, interface calls,
function values, closures, a function value passed to a pure callee such as
`strings.Map`, impure standard-library functions such as `strings.Contains`,
calls that `unused-result` reports, explicit blank assignments, and
benchmark functions and benchmark closures.

## False-Positive Boundary

A report means the callee is proven to have no side effects. Its arguments
are still evaluated and it may still panic, as `strings.Repeat(s, -1)` does,
so removing the call can drop an argument's side effects or a panic; using
the result is always safe. Purity follows Staticcheck: a `fmt.Sprint`
family call is pure even when an argument's `String` method has side effects.

## Preset

The defect is a lost result, and every report is proven, so the rule joins
the opt-in `suspicious` preset with the correctness category, like the other
Staticcheck counterparts. Promotion to the default preset is a separate
compatibility decision.

## Tier, Generated Files, Versions, And Suppressions

The rule runs at the control-flow tier and declares `RequiresEffectFacts` and
`RequiresPurityFacts`, so purity is derived only when it is selected. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

No fix is offered; the call may be meant to be assigned or removed.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found no reports, so the rule is preventive. An earlier draft
that also reported values assigned only to blank found four hits, all
deliberate `_ =` assignments in tests that exercise API surfaces, which is
why the rule reports only call statements. Ten golib modules did not load in
that checkout because of in-progress cross-module changes:
`go-identity/oauth`, `go-identity/reference`, `go-oauth-server` and its
`device`, `oidc` and `postgres` modules, `go-passkey`, and `go-scim` with its
`organization` and `postgres` modules. Those load failures are not caused by
the rule.

Each call statement costs one fact lookup. Selecting the rule makes the run
derive purity facts, which builds bounded SSA programs for the linted
packages and their selected-module dependencies.

## Compatibility

This is a new opt-in rule in the suspicious preset and changes no existing
rule.
