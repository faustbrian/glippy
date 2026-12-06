# Narrowing Integer Conversion Rule Admission, 2026-12-06

## Defect

A conversion between integer types keeps the low bits of the value
([Go spec, conversions between numeric types](https://go.dev/ref/spec#Conversions)):

```go
func quantity(n int64) int32 {
	return int32(n)
}
```

When `n` doesn't fit in an `int32`, the result wraps to an unrelated
number, and a negative value converted to an unsigned type becomes a large
positive one. Nothing fails. For amounts in minor units, quantities and
identifiers that come from input, the program goes on with a wrong value.
DEVELOP-6608 asks for the gosec G115 equivalent.

## Existing Coverage

No Glippy rule reports integer conversions. `mismatched-bit-width` and
`oversized-shift` look at bit arithmetic, and `string-rune-truncation` at
string slicing. gosec G115 (`analyzers/conversion_overflow.go` in gosec
v2.29.0) reports a conversion whose source type has values the target type
lacks, unless the operand is a constant that fits or its SSA range analysis
finds a bounds check, treating `int`, `uint` and `uintptr` as 64 bits.

## Contract

The rule runs on the SSA form of each function and function literal. It
reports an explicit conversion `T(x)` between integer types when the
target `T` cannot hold every value of `x`'s type and the values `x` can
hold at that point are not known to fit. `int`, `uint` and `uintptr` are 32
bits wide on some targets and 64 on others, and the rule doesn't know which
targets a module builds for, so a value of one of them can hold any 64-bit
value, while a conversion to one of them from a fixed-width type must fit
in 32 bits. Between two of them the width is the same on every target. The values `x` can hold come from:

- its definition: a constant; a widening conversion of a narrower value;
  `len` or `cap`, as large as a 64-bit `int`; a mask `x & c` with a
  non-negative constant; a remainder
  by a constant, non-negative when the dividend is; a right shift of an
  unsigned value by a constant; the addition or subtraction of a constant
  when the result stays within the type, and otherwise the type's full
  range; `min` and `max`;
  `strconv.ParseInt` and `ParseUint` with a constant bit size, which both
  return the bit size's limit on a range error; and the union of the values
  merged at a branch;
- a loop counter that grows by one while a comparison on every path back
  to the loop keeps it, or its next value, below another value of its type,
  which keeps its start as a lower bound, and the mirror for a counter that
  shrinks by one while a comparison keeps it above another value; the
  guard means the step can't pass the type's limit. A counter with any
  other step or guard has its type's full range; and
- every comparison of `x` with a constant that holds on all paths to the
  conversion: the branch of an `if` whose block dominates it, including
  conjuncts and disjuncts and early returns. A check on a widening
  conversion of `x`, as `uint64(x) <= math.MaxInt64` for a `uint`, bounds
  `x` too. A field read again counts as
  the same value, unless a store to that field of any struct of its type,
  or to a whole struct of its type, can run after the check and before the
  conversion.

Conversions to and from floating-point types and conversions of type
parameters are not checked. gosec skips `int`, `uint` and `uintptr`
conversions among each other as having the same width; this rule reports
`int` to `uint` like `int64` to `uint64`, because a negative value wraps the
same way. gosec also treats `int` as 64 bits wide, so it doesn't report
`int64` to `int`; this rule does, because the value wraps on a 32-bit
target.

## Near Misses

Each has a fixture: widening conversions; conversions among `int`, `uint`,
`uintptr` and a named `int`, and from `int32` to `int`; constants that fit;
an early return outside both limits; a guarded block with both limits, also
with the constant on the left; a non-negative check before a conversion to
unsigned; checks on `uint64(x)` and `int64(x)`; `==` and the else branch
of `!=`; `len`, `cap` and a bounded
remainder of `len`; masks, unsigned remainders and shifts; a clamp with
`min` and `max`; `ParseInt` and `ParseUint` with 8, 31 and 32 bit sizes;
values merged from two constants; loop counters bounded by a constant,
ranging over a slice, and counting down; a constant offset that stays in
range; a repeated field read through a value, including a range value the
loop stores each iteration, and through a pointer; forty conditional
increments of one counter, which must finish quickly; float conversions;
and a type parameter.

The positives cover a check of only one limit, a check of another value or
against a variable, a check on only one path, a 64-bit parse, a loop
bounded by a variable, wide masks, a one-sided `min`, signed shifts and
remainders, offsets that wrap, `int64` to `int` and `uint64` to `uint`, a
constant added to a merged value or to a loop counter that wraps, an
unsigned countdown guarded by `i >= 0`, a loop step of `1 << 62`, a field
stored to after its check directly, through a whole-struct store and
through another pointer, `ParseUint` with bit size 0, and a conversion
inside a function literal.

## False-Positive Boundary

Most conversions in real code are safe because of facts the rule can't
see: a count that is bounded by a configuration limit checked elsewhere, a
length that no real input reaches, a database identifier that is never
negative, or a value checked against a variable. A conversion written to
wrap on purpose, as in hashing, is reported too. Each needs a reasoned
suppression, a check the rule recognizes, or a wider type.

## Frequency And Classification

A read-only run over the 10 application modules under the monorepo's
`apps` and the 92 golib `go-*` modules reported 1,472 findings: 824 in
production code at 784 sites, 282 of them in the applications, and 648 in
tests. The most common pairs are `int` to `uint32` (155), `int` to
`uint64` (122), `int64` to `uint64` (94), `uint64` to `int` (60) and
`uint64` to `int64` (49). An earlier draft reported 882 production
findings; following any `ParseInt` and `ParseUint` bit size and matching a
field read again after its check removed 58 of them.

The production sites fall into these groups, which overlap:

- 150 convert `len` or `cap` to a 32-bit or 16-bit type for a wire
  format, a length prefix or a count field, where no real input is that
  long.
- 307 move counters, positions, ordinals, versions, fencing tokens and
  page limits between signed database columns and unsigned domain types,
  where the value is non-negative and bounded by the domain.
- 47 are bit manipulation: hashing, encodings and byte extraction with
  shifts and masks, which wrap on purpose.
- 49 convert durations and Unix times between signed and unsigned
  nanoseconds.
- 81 already carry a `//nolint:gosec` or `// #nosec G115` comment from a
  past gosec run, which records that the site was reviewed.

The sampled sites in the applications and the libraries that move money,
quantities and identifiers were checked by hand. One is a real wrap:
`track-rpc-benchmark` checks its connection-count flag only for being
positive before converting it to `int32`, filed as DEVELOP-6656 under
DEVELOP-4738. It affects only that developer command. The rate
application's currency exponents and money scales are checked against
constants before conversion; the scale check is on a value computed from
`len` and an index, which the rule can't bound, so it is reported. No other
sampled site wraps on input the program accepts.

The rule loads no extra packages. Each conversion walks its block's
dominator chain and the values it is built from, with a guard against
cycles, so the cost is proportional to the function's size per conversion.

## Preset

Almost every finding is a conversion that is correct for every value the
program produces, and the corpus has one low-impact true positive in more
than 800 production sites. Reporting them by default would fail the
correctness and suspicious bar, so the rule is admitted to the opt-in
`restriction` preset, enabled by exact ID, with the correctness and
suspicious categories, for a codebase that wants every narrowing
conversion checked or suppressed with a reason, as gosec G115 does. A
narrower default form was considered: a value from `strconv.ParseInt` or
`ParseUint` with a wider bit size converted straight to a narrower type is
almost always a defect. The corpus has no such site, so no narrow form is
admitted.

## Tier, Generated Files, Versions, And Suppressions

The rule needs SSA to follow values and dominating branches. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions. Existing `//nolint:gosec` and
`// #nosec G115` comments are not Glippy suppressions.

## Fix

None. Whether to reject, clamp or widen an out-of-range value is a program
decision.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
