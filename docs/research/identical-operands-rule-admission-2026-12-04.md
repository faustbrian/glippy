# Identical Operands Rule Admission, 2026-12-04

## Defect

A binary operator with the same expression on both sides has a fixed
result:

```go
if left.ID == left.ID { // always true; right.ID was meant
	merge(left, right)
}
delta := end - end // always zero
```

The operand was almost always copied and not updated. Staticcheck reports
this as SA4000, and its source notes that the check "has caught several bugs
in real code" with only two false-positive reports since 2017. This is the
first port of the [Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

The compiler and `go vet` accept these expressions. `self-assignment` covers
`x = x`, `duplicate-condition` covers a repeated if/else-if condition, and
`contradictory-condition` covers the contradictory subset of the vet bools
analyzer, which needs a constant on one side. None reports `a == a`,
`a - a`, or `b && b`.

## Contract

The rule reports a binary expression whose operator is `==`, `!=`, `<`,
`<=`, `>`, `>=`, `-`, `/`, `%`, `&`, `|`, `^`, `&^`, `&&`, or `||` and whose
two operands print identically, at the range of the whole expression. These
are Staticcheck's operators. `+` and `*` are left out, because `a + a` and
`a * a` are meaningful.

## Near Misses

These do not report, and each has a fixture:

- floating-point operands, including named float types, arrays of floats,
  and structs with a float field, because `x != x` is the NaN test;
- type parameters whose type set may contain a float, including
  `comparable`, `int | float64`, `[4]E` with a float `E`, and a struct term
  with a float field;
- interface operands such as `any` and `error`, which may hold a float;
- `var _ = T{} == T{}`, the compile-time assertion that `T` is comparable,
  also inside a function literal;
- `+`, `*`, and `<<` on the same operand, and operands that print
  differently, such as `a == (a)`.

## Deliberate Differences From Staticcheck

On Staticcheck's own fixtures, the rule reports exactly Staticcheck's
positives. It reports fewer on four shapes, each with a fixture, to avoid
false positives or keep the type walk simple:

- **Calls.** Staticcheck reports `next() - next()` and exempts only the
  `math/rand` functions. A call can return a different value each time, so
  the rule skips any operand with a call other than a type conversion or the
  `len`, `cap`, `min`, `max`, `real`, `imag`, or `complex` builtins.
- **Channel receives.** `<-ch == <-ch` reads two values.
- **Complex numbers.** A complex value with a NaN part is unequal to
  itself, like a float, so complex operands are skipped too.
- **Combined constraints.** Each embedded constraint counts on its own
  instead of being intersected, so `[T interface{ comparable; ~int }]` with
  `x == x` is skipped because `comparable` alone may hold a float.
  Staticcheck reduces the type set to `~int` and reports it.

Untyped float and complex constants, such as `1.5 == 1.5`, cannot be NaN and
are still reported, as Staticcheck does.

Staticcheck v0.8.1 also crashes with a stack overflow on a self-referential
constraint such as `[T interface{ ~[1]T }]`. The rule expands each type
parameter once, so it reports `x == x` there without recursing.

## False-Positive Boundary

With calls and receives excluded, both operands are the same side-effect-free
expression evaluated twice, and the result is fixed. The one exception is
`&T{} == &T{}`, two separate allocations whose comparison the Go
specification leaves unspecified for zero-size types; Staticcheck reports it
too, and it is a mistake either way. A deliberate reflexive
comparison, for example in a test of an equality method, can keep a reasoned
suppression.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. A fixed result from a copied operand is almost always wrong, and
Staticcheck enables SA4000 by default, but adding a rule to the default
preset is an adoption-affecting change under the compatibility policy. Like
the other correctness-category rules admitted this cycle, it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted to `correctness` in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize floats, conversions, and builtins. It
visits binary expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Which operand was meant is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked. The
rule guards against a rare but certain mistake rather than an existing
backlog.

Each binary expression costs an operator check, a type walk, and, only for
repeatable operands, two printer passes. The focused benchmark is
`BenchmarkIdenticalOperandsPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it; the dogfood run
found no hits in the repositories it loaded.
