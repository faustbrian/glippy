# If Else Chain Rule Admission, 2026-12-07

## Convention

An `if` followed by two or more else branches reads as a list of cases,
which a tagless `switch` writes with one keyword per case. gocritic reports
this as `ifElseChain` with a default `minThreshold` of 2.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports the first `if` of a chain with two or more else branches
when no `if` in the chain has an initializer. A single `else` or a single
`else if` is not reported. An `if` that follows `else` is part of the chain
and is not reported on its own.

## Fixtures

The fixture takes gocritic's `ifElseChain` testdata, leaving out one positive
whose shape repeats another, and gives the same five reports, including
chains nested in another chain's branches, and no report for a single else,
a single else-if, nested plain ifs or chains with an initializer.

## Divergence From gocritic

gocritic checks only function declarations' bodies; this rule also checks
function literals at package level.

## Preset

The rule joins the opt-in `pedantic` preset, because a short chain is
often clearer than a switch and the report is a matter of taste. Only the
`pedantic` profile enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits only the node kinds it needs, skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered: rewriting to a switch must move comments and keep the
branch bodies' scopes, and gocritic offers none.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the private application monorepo and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported 258 chains in 67 modules, 21 in the applications and 237
in golib, 53 of them in test files. All are the intended shape. The count is
why the rule is in `pedantic` rather than `style`. The check follows each
chain once.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
