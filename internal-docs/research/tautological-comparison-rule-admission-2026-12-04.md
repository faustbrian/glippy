# Tautological Comparison Rule Admission, 2026-12-04

## Defect

Some expressions produce a narrower range than their type allows, and a
comparison against a constant outside that range always has the same
result:

```go
if len(items) < 0 { // never true
	return errEmpty
}
```

The branch is dead, and the comparison usually meant another bound, such as
`len(items) == 0`. This is item 7 of DEVELOP-6496.

## Existing Coverage

`impossible-comparison`, in the default `correctness` preset, already reports
comparisons that the operand's own integer type decides, such as an unsigned
value below zero or a `byte` above 255. `contradictory-condition`,
`duplicate-condition`, and `subsumed-condition` compare conditions with each
other. Neither knows that `len` is never negative, that `int(b)` for a `byte`
stays below 256, or that `x & 0xF` stays below 16. Staticcheck's SA4003, on the
external application codebase's golangci floor, reports pointless comparisons of
unsigned values; this rule does not depend on it.

## Contract

The rule reports a comparison `<`, `<=`, `>`, `>=`, `==`, or `!=` between an
integer constant and an expression whose construction bounds it, when every
value in that bound gives the same result. The bounded expressions are:

- a call of the builtin `len`, `cap`, or `copy`, which is never negative;
- a conversion to an integer type that can hold its whole operand range,
  from a bounded expression or from a fixed-size integer type, such as
  `int(b)` for a `byte` or `int64(u)` for a `uint32`;
- a bitwise AND with a non-negative constant mask, between zero and the
  mask; and
- a remainder by a positive constant `n`, between `-(n-1)` and `n-1`, or
  between zero and `n-1` for an unsigned operand.

A remainder by one has the single value zero, so `x % one == 0` is always
true for a named constant `one` equal to 1. Since 2026-12-06 a remainder by
the literal `1` is left to `modulo-by-one`, which reports the remainder
itself, so a comparison such as `x % 1 == 0` is reported once. Comparisons the operand's own type decides are left to
`impossible-comparison`, so the two rules never report the same comparison.
Constants whose defining syntax depends on the target architecture, such as
`math.MaxInt` or `bits.UintSize`, are not reported, because they can go
either way on another target, and constants without available defining
syntax, such as imported constants, are treated conservatively, as
`impossible-comparison` treats them.

The rule is the Glippy counterpart of Staticcheck's SA4024, which reports a
builtin's result compared with a value it cannot have, such as
`len(x) < 0`. Staticcheck's SA4028, which reports `x % 1`, is covered by
`modulo-by-one`.

## Near Misses

These do not report, and each has a fixture: reachable bounds such as
`len(items) == 0` or `len(items) < limit`, a user function named like a
builtin, unsigned and `uint8` extremes, a mask or remainder that can reach the
constant, a negative mask, a remainder by a named constant that can reach it,
a conversion that may truncate, such as `int32(len(items))` or `int8(wide)`,
`strings.Index`, comparisons between two non-constant operands,
constant-only comparisons, overflow guards against `math.MaxInt` and
`bits.UintSize`, a conversion from a type parameter, and comparisons such as
`uint32(s) < 0` that `impossible-comparison` reports instead; a fixture runs
both rules together and checks that each comparison is reported once.

## False-Positive Boundary

A report is a proof within Go's semantics: the bounded expression cannot
produce a value that changes the result. Conversions to `int`, `uint`, and
`uintptr` assume a 32-bit platform when deciding whether a range fits, so a
range that only fits on 64-bit platforms is not used.

## Preset

The defect is a dead or wrong branch, and every report is proven, so the rule
joins the opt-in `suspicious` preset with the correctness category, like
`case-folded-literal-mismatch`. Promotion to the default preset is a separate
compatibility decision.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for constants, builtins, and conversions. It visits
binary expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered; the intended bound is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten applications under the codebase's `apps`
directory and all 139 `golib` modules found no hits. The rule is preventive:
within its contract every report is a proven constant comparison, and the
fixtures confirm each bounded form.

Each visited comparison does constant work bounded by the expression depth
it inspects. The focused benchmark is
`BenchmarkTautologicalComparisonPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and changes no existing
rule.
