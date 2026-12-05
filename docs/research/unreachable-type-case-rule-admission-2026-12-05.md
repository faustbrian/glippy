# Unreachable Type Case Rule Admission, 2026-12-05

## Defect

A type switch tries its cases in source order. When an earlier case names an
interface that a later case's type implements, every value of the later type
matches the earlier case, so the later case never runs.

Staticcheck reports this as SA4020. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports it. The Go compiler rejects duplicate case types but not
shadowed ones, and `type-switch-reassertion` is about the case bodies.

## Contract

For each pair of case clauses in a type switch, the rule reports the later
clause when a type in the earlier clause is an interface, not a type
parameter, and a type in the later clause implements it. The message names the
first such pair, and the range covers the later clause's `case` through its
colon. `nil` cases and `default` are ignored.

## Near Misses

These do not report, and each has a fixture: a concrete type before an
interface it implements; a larger interface before a smaller one; a type
parameter before a concrete type; a single case; `default` alone; and `nil`
after `interface{}`.

## Parity With Staticcheck

On Staticcheck's two SA4020 fixtures the rule reports exactly Staticcheck's
ten clauses with Staticcheck's messages. Like Staticcheck, it reports a clause
once for every earlier clause that shadows it.

## Preset

The rule joins the `suspicious` preset with the categories named below. Adding
a rule to the default preset is an adoption-affecting change under the
compatibility policy, so like the other Staticcheck ports it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted in a separate, announced change.

Categories: correctness and suspicious.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information. It visits type switches, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. Reordering cases changes which body runs for values that match both, so
it is left to the author.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
A switch with n cases costs O(n^2) implementation checks.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
