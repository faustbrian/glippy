# Single Case Switch Rule Admission, 2026-12-07

## Convention

A `switch` or type switch with one case that lists one value is an `if`
statement written with more structure, and one with only a `default` clause
is a plain block. gocritic reports both as `singleCaseSwitch`, with two
messages. `single-case-select` already covers `select`; this rule covers
`switch`.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports a switch or type switch with exactly one clause when the
clause lists one value (message key `single-case-switch`) or none (key
`default-only-switch`). A clause that breaks out of the switch is skipped:
an unlabeled `break` outside nested `for`, `range`, `select`, `switch` and
type switch statements and function literals, or any labeled `break`.

## Fixtures

The fixture takes representative cases from gocritic's `singleCaseSwitch`
testdata, and the reports match, including breaks
inside nested loops, selects and switches, which do not leave the outer
switch. Near misses cover two clauses, a case with a default, a case with
two values, a direct `break`, and a labeled `break` to an outer loop.

## Divergence From gocritic

gocritic descends into a nested type switch when looking for a `break` and
does not treat it as a boundary, so a `break` inside one skips the outer
switch there; here it does not, because that `break` leaves only the inner
type switch. Any labeled
`break` skips the switch here, which is more conservative than gocritic.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits only the node kinds it needs, skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered because the rewrite to an `if` depends on the switch
form, and gocritic offers none.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported 171 switches in 29 modules, one in the applications and
170 in golib, all with a single one-value case and none in a default-only
switch. All are the intended shape. Many are deliberate, written to keep a
comparison in one place, and some carry a `//nolint:gocritic` comment from
the golangci-lint setup, which Glippy does not read; a project that keeps
that style leaves the opt-in rule off or suppresses it. The check walks each
switch body once.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
