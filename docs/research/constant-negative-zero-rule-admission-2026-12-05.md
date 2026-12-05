# Constant Negative Zero Rule Admission, 2026-12-05

## Defect

IEEE 754 zero has a sign, but Go constants are exact and cannot express a
negative zero. `-0.0`, `float64(-0)`, and `-float64(0)` are all positive
zero at run time:

```go
lower := -0.0 // positive zero
```

Code that writes them wants a negative zero, for example as a starting
value or a sentinel, and silently gets a positive one.
`math.Copysign(0, -1)` produces a real negative zero. Staticcheck reports
this as SA4026. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports these constants, and `go vet` and the compiler
accept them.

## Contract

The rule reports, with any parentheses around operands and conversion
types:

- `-0.0`, a negated float literal spelled exactly `0.0`;
- `-float32(0)`, `-float64(0)`, `-float32(0.0)`, and `-float64(0.0)`;
- `float32(-0)` and `float64(-0)`.

The conversion must name the predeclared `float32` or `float64`. The help
points at `math.Copysign(0, -1)`.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's or
added here: a negated named constant (`-x`), other spellings of zero such as
`-0.`, `-.0`, `-0.00`, and `-0e0`, integer `-0`, `+0.0`, nonzero values,
`float64(+0)`, conversions through an alias such as `float64x(-0)`,
conversions to other types such as `complex128(-0)`, calls of functions and
function literals, and a local type named `float64` that shadows the
predeclared one. `float32(-0.0)` and `-float64(-0.0)` report only the
inner `-0.0`, as in Staticcheck.

## Parity With Staticcheck

On Staticcheck's SA4026 fixture the rule reports exactly Staticcheck's
positives. On the additional probes it reports the same positives except a
conversion to a local type that shadows `float64`, such as
`type float64 int`, which Staticcheck matches by name. That conversion may
not produce a float at all, so the rule does not report it.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. Writing a negative zero constant is almost always a mistake,
but adding a rule to the default preset is an adoption-affecting change
under the compatibility policy. The `strict` and `pedantic` profiles enable
it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to check that a conversion names the predeclared
float type. It visits unary and call expressions, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Staticcheck suggests `math.Copysign(0, -1)`, but that
changes the value from positive to negative zero, which changes the
program's behaviour; whether the code needs a negative zero or a plain zero
is the author's decision.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application
monorepo at `ae64a43e27`, the 139 modules under the local `go-*`
checkouts, and Glippy itself reported nothing. Three `go-*` modules did
not load because their local dependencies are out of step
(`go-identity/oauth`, `go-identity/reference`, and `go-passkey`), so they
were not checked.

Each unary or call expression costs a constant-time check. The focused
benchmark is `BenchmarkConstantArithmeticRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset, any existing rule, or the `default` or `recommended`
profiles, so it is a minor change. The `strict` and `pedantic` profiles now
include it.
