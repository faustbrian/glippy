# Double Negation Rule Admission, 2026-12-04

## Defect

`!!b` is `b`. The second negation is usually a typo for a single one or a
leftover from editing a condition.

Staticcheck reports this as SA4013. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule reports a double negation, and `go vet` accepts it.

## Contract

The rule reports a `!` whose operand, looking through parentheses, is
another `!`, at the range of the outer expression.

## Near Misses

These do not report, and each has a fixture: single negations, two
separate negations joined by `&&`, and a doubled arithmetic minus. A
double negation with a comment between the operators is reported without a
fix.

## Parity With Staticcheck

On Staticcheck's SA4013 fixture the rule reports exactly Staticcheck's positives.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The pattern is almost always a mistake, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits unary expressions. It skips generated files, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

The suggestion fix `use-single-negation` keeps one `!`. Staticcheck also
offers removing both, but Glippy's fix engine allows one fix per safety class
per diagnostic, and a typo for a single negation is the more common mistake.
It is a suggestion because removing both may be what was meant. No fix is
offered when a comment sits between the two operators, because the fix would
drop it.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each node costs a constant-time check. The focused benchmark for this batch is
`BenchmarkDeadLogicRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
