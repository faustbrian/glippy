# Pointless Integer Rounding Rule Admission, 2026-12-04

## Defect

A float converted from an integer is already whole and finite. Rounding it
is a no-op, and checking it for NaN or infinity always gives false:

```go
seconds := math.Ceil(float64(count)) // count is already whole
```

Staticcheck reports this as SA4015. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

`integer-division-before-conversion` reports a converted division of two
basic integer types, such as `float64(a / b)`, unless the quotient is an
exact constant. No rule reports rounding a
converted integer otherwise.

## Contract

The rule reports a call to `math.Ceil`, `math.Floor`, `math.Trunc`,
`math.IsNaN`, or `math.IsInf` whose first argument is a non-constant
conversion of a value whose type is an integer or a type parameter whose
every constraint term, following embedded constraints, is an integer.

## Near Misses

These do not report, and each has a fixture: conversions from floats,
constant conversions, other math functions, arithmetic on the converted
value, a converted value stored in a variable first, type parameters whose
constraint includes a float, and a converted division that
`integer-division-before-conversion` already reports, so one mistake gets one
diagnostic. A division of type parameters, which that rule does not report,
is reported here.

## Parity With Staticcheck

On Staticcheck's SA4015 fixtures the rule reports exactly Staticcheck's
positives. Staticcheck follows a converted value through a local variable;
the rule checks only conversions written as the argument. Staticcheck also
reports a converted division of basic integers; the rule leaves it to
`integer-division-before-conversion`.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The pattern is almost always a mistake, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the operand type. It visits call expressions. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered: whether to drop the call or compute the value in floating
point is a program decision.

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
