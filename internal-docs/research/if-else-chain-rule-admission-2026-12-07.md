# If Else Chain Rule Admission, 2026-12-07

## Convention

An `if` followed by two or more else branches reads as a list of cases,
which a tagless `switch` writes with one keyword per case. gocritic reports
this as `ifElseChain` with a default `minThreshold` of 2.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule follows gocritic's walk down a chain. From the first `if`, it
counts the else branches until it reaches an `if` with an initializer,
where it gives up, and reports the start when the count is two or more. An
`else if` the walk did not pass, because an earlier `if` had an
initializer, starts a walk of its own. So `if x := f(); x > 0 {} else if a
{} else if b {} else {}` is reported at `if a`. A single `else` or a
single `else if` is not reported.

## Fixtures

The fixture takes gocritic's `ifElseChain` testdata, leaving out one positive
whose shape repeats another, and gives the same five reports, including
chains nested in another chain's branches, and no report for a single else,
a single else-if, nested plain ifs or chains with an initializer. An added
positive has an initializer on the first `if` and is reported at the first
`else if`, as gocritic reports it.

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
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported 258 chains in 67 modules, 21 in the applications and 237
in golib, 53 of them in test files. All are the intended shape. The count is
why the rule is in `pedantic` rather than `style`. The check follows each
chain once.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
