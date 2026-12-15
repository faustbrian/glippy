# Manual Hypot Rule Admission, 2026-12-04

## Defect

A distance written as the square root of two squares fails outside a narrow
range:

```go
distance := math.Sqrt(dx*dx + dy*dy)
```

The squares overflow to `+Inf` once an operand exceeds about 1.3e154, so the
result is `+Inf` even when the true distance is an ordinary float64. Below
about 1.5e-154 the squares become subnormal and lose precision, and below
about 1.6e-162 they reach zero. `math.Hypot(dx, dy)` scales the operands to
avoid that intermediate overflow and underflow. This is the Go form of the
long-standing `hypot` hint in clippy's `imprecise_flops`, for
`(x.powi(2) + y.powi(2)).sqrt()`. The
[clippy catch-up review](clippy-catch-up-2026-12-03.md) listed it because
Rust 1.100 extended the hint to the fused form `x.mul_add(x, y * y).sqrt()`;
that form's Go equivalent, `math.Sqrt(math.FMA(x, x, y*y))`, is not ported and
is listed as a limitation.

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not report it, and no Glippy rule
inspects floating-point formulas.

## Contract

The rule reports a direct `math.Sqrt` call, through a qualified, aliased, or
dot import, whose argument is the sum of exactly two squares. A square is
`x*x`, where both operands are the same identifier, field selection chain, or
literal, or `math.Pow(x, 2)` with a constant exponent equal to 2. Other
operands, such as calls, index expressions, dereferences, and conversions, are
skipped conservatively; for calls, `f()*f()` also evaluates `f` twice where
`math.Hypot(f(), ...)` would evaluate it once. An argument that is entirely
constant is skipped, because the compiler evaluates it exactly and an overflow
there is a compile error. The range is the `math.Sqrt` call.

## Near Misses

These do not report, and each has a fixture: three squares; mixed products,
differences, and a non-square term; the same field on different receivers and
different fields on the same receiver; calls and index expressions; entirely
constant arguments such as `3*3 + 4*4` and `math.Pi*math.Pi + math.E*math.E`;
the `math.FMA` form; other exponents and non-constant exponents; products of
different literals; other functions such as `math.Cbrt`, look-alike methods,
local functions, and function values; `math.Hypot` itself; and `math.Sqrt` of
a plain value.

## False-Positive Boundary

Every report computes a Euclidean norm from at least one variable operand,
which `math.Hypot` computes without intermediate overflow or underflow. Code
whose operands are provably small, such as bounded screen coordinates, loses
nothing by switching but may keep the formula with a reasoned suppression.
`math.Hypot` is somewhat slower, which matters only in hot loops.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `math` functions and identifier identity. It
visits call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The rewrite deliberately changes results near the overflow
and underflow limits, can differ in low-order bits, and treats infinite and
NaN operands differently: `math.Hypot(+Inf, NaN)` is `+Inf` where the formula
gives NaN. That is a numeric behavior change, and the operands have to be
chosen from the two squares.

## Frequency, Cost, And Dogfood

The catch-up prototype found no square root of two squares over the external
application codebase and the reusable `go-*` modules. Only two packages call
`math.Sqrt` at all, `go-geo` and `go-adaptive-throttle`, and the implemented
rule reports nothing in either. The rule is preventive.

Each call expression costs one function resolution before any further work,
with no extra package loading. The focused benchmark is
`BenchmarkManualHypotPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change under the
[compatibility policy](../../docs/compatibility-policy.md).
