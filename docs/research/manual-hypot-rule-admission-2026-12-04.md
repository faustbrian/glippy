# Manual Hypot Rule Admission, 2026-12-04

## Defect

A distance written as the square root of two squares fails outside a narrow
range:

```go
distance := math.Sqrt(dx*dx + dy*dy)
```

The squares overflow to `+Inf` once an operand exceeds about 1.3e154 and
underflow to zero below about 1.5e-154, so the result is `+Inf` or `0` even
when the true distance is an ordinary float64. `math.Hypot(dx, dy)` scales
the operands and is correct across the whole range. This is the Go form of
the `hypot` suggestion that clippy's `imprecise_flops` gained in Rust 1.100,
recorded in the [clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not report it, and no Glippy rule
inspects floating-point formulas.

## Contract

The rule reports a direct `math.Sqrt` call, through a qualified, aliased, or
dot import, whose argument is the sum of exactly two squares. A square is
`x*x`, where both operands are the same identifier, field selection chain, or
literal, or `math.Pow(x, 2)` with a constant exponent equal to 2. Operands with
calls or index expressions are skipped, because `f()*f()` evaluates `f`
twice and `math.Hypot(f(), ...)` would evaluate it once. The range is the
`math.Sqrt` call.

## Near Misses

These do not report, and each has a fixture: three squares; mixed products,
differences, and a non-square term; different fields on either side; calls
and index expressions; other exponents and non-constant exponents; products
of different literals; other functions such as `math.Cbrt`, look-alike
methods, local functions, and function values; `math.Hypot` itself; and
`math.Sqrt` of a plain value.

## False-Positive Boundary

Every report computes a Euclidean norm that `math.Hypot` computes more
robustly. Code whose operands are provably small, such as bounded screen
coordinates, loses nothing by switching but may keep the formula with a
reasoned suppression. `math.Hypot` is somewhat slower, which matters only in
hot loops.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `math` functions and identifier identity. It
visits call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The rewrite deliberately changes results near the overflow
and underflow limits, so it is a numeric behavior change, and the operands
have to be chosen from the two squares.

## Frequency, Cost, And Dogfood

The catch-up prototype found no square root of two squares over the private
application monorepo and the reusable `go-*` modules. Only two packages call
`math.Sqrt` at all, `go-geo` and `go-adaptive-throttle`, and the implemented
rule reports nothing in either. The rule is preventive.

Each call expression costs one function resolution before any further work,
with no extra package loading. The focused benchmark is
`BenchmarkManualHypotPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change under the
[compatibility policy](../compatibility-policy.md).
