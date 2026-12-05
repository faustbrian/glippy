# Literal Division Truncates To Zero Rule Admission, 2026-12-05

## Defect

Dividing two integer literals is integer division, even where the result
becomes a float, so the result truncates:

```go
root := math.Pow(x, 1/2) // 1/2 is 0, so root is always 1
const ratio float64 = 2 / 3 // 0
```

A fraction was almost certainly meant. Staticcheck reports this as SA4025.
This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

`integer-division-before-conversion` reports an integer division converted
to a float, such as `float64(a / b)` or `float64(2 / 3)`, unless the
quotient is an exact constant. It does not report a literal division that
is not converted, such as `math.Pow(x, 1/2)` or `const c float64 = 2 / 3`,
nor a converted division whose exact quotient is 0, such as
`float64(0 / 2)`. `go vet` and the compiler accept all of these.

## Contract

The rule reports a `/` expression whose operands are both integer
literals, optionally signed and parenthesized, such as `2`, `-3`, `0x1`, or
`(2)`, when the constant quotient is 0. The message quotes the division.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's or
added here: exact divisions (`4 / 2`), truncating divisions with a nonzero
result (`4 / 3`, `-4 / 3`), float literals on either side (`2 / 3.`,
`2.0 / 3`), rune literals (`'a' / 'b'`), named constants (`n / 2`),
variables on either side, `%`, and a division nested in a larger
converted expression such as `float64(2/3 + 1)`, which reports only the
division.

## Overlap With `integer-division-before-conversion`

A division that `integer-division-before-conversion` reports at its
conversion, such as `float64(2 / 3)`, is left to that rule, so one mistake
gets one diagnostic. Both rules are in the `suspicious` preset. Divisions
that rule does not report, such as `float64(0 / 2)` and `int64(1 / 2)`, are
reported here.

The rule checks whether `integer-division-before-conversion` would report
the conversion, not whether it is enabled. When that rule is turned off,
suppressed on the line, or not enabled, as when this rule is enabled on
its own under the `default` or `recommended` profile, a converted division
such as `float64(2 / 3)` is not reported at all.

## Parity With Staticcheck

On Staticcheck's SA4025 fixture the rule reports Staticcheck's positives,
except `float64(2 / 3)`, which `integer-division-before-conversion`
reports. With both rules enabled, as the `suspicious` preset does, every
Staticcheck positive on the fixture and on the additional probes is
reported exactly once.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories, like `integer-division-before-conversion`. The division is
almost always a mistake, but adding a rule to the default preset is an
adoption-affecting change under the compatibility policy. The `strict` and
`pedantic` profiles enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to read the constant quotient and to check whether
`integer-division-before-conversion` reports the enclosing conversion. It
visits binary expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered, as in Staticcheck: the intended value could be `2.0 / 3`,
a different constant, or 0, and only the author knows which.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application
monorepo at `ae64a43e27`, the 139 modules under the local `go-*`
checkouts, and Glippy itself reported nothing. Three `go-*` modules did
not load because their local dependencies are out of step
(`go-identity/oauth`, `go-identity/reference`, and `go-passkey`), so they
were not checked.

Each binary expression costs a constant-time check; only a division that
truncates to 0 looks at its enclosing expression. The focused benchmark is
`BenchmarkConstantArithmeticRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset, any existing rule, or the `default` or `recommended`
profiles, so it is a minor change. The `strict` and `pedantic` profiles now
include it.
