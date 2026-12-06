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
  return the bit size's limit on a range error, where a bit size written as
  0 or `strconv.IntSize` fits `int` for `ParseInt` and `uint` for
  `ParseUint` on every target; and the union of the values
  merged at a branch;
- a loop counter that steps by one, which keeps its start as a bound when
  the step can't wrap: a comparison of the counter with another value of
  its type dominates the step, as in `for i := 0; i < n; i++`, or a
  comparison of the stepped value dominates the way back to the loop while
  the start is below the type's limit, as in a range loop that adds one and
  checks the sum against the length. A value stepped by one where a
  comparison of the counter dominates it is clamped to the type's limit.
  A counter with any other step or guard, or with steps of both kinds,
  has its type's full range; and
- every comparison of `x` with a constant that holds on all paths to the
  conversion: the branch of an `if` whose block dominates it, including
  conjuncts and disjuncts and early returns. A check on a conversion of
  `x` that widens on every target, as `uint64(x) <= math.MaxInt64` for a
  `uint`, bounds `x` too; `int(x)` for an `int64` doesn't. A field read again counts as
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
unsigned; checks on `uint64(x)` and `int64(x)`; `==` and the else branch of
`!=`; `len`, `cap` and a bounded remainder of `len`; masks, unsigned
remainders and shifts; a clamp with `min` and `max`; `ParseInt` and
`ParseUint` with 8, 31 and 32 bit sizes, and with 0 and `strconv.IntSize`
converted to `int` and `uint`; values merged from two constants; loop
counters bounded by a constant, ranging over a slice, and counting down; a
constant offset that stays in range; a repeated field read through a value,
including a range value the loop stores each iteration, and through a
pointer; forty conditional increments of one counter, which must finish
quickly; a store through a type-parameter pointer in a generic function; a
counter plus one inside the loop's guard; float conversions; and a type
parameter.

The positives cover a check of only one limit, a check of another value or
against a variable, a check on only one path, a 64-bit parse, a loop
bounded by a variable, wide masks, a one-sided `min`, signed shifts and
remainders, offsets that wrap, `int64` to `int` and `uint64` to `uint`, a
constant added to a merged value or to a loop counter that wraps, an
unsigned countdown guarded by `i >= 0`, a loop step of `1 << 62`, a sum
used before the loop's guard, a counter that may start at the limit, a
counter shrinking toward a variable, a check on `int(x)` for an `int64`, a
`ParseInt` whose arguments come from one multi-value call, a field stored
to after its check directly, through a whole-struct store and through
another pointer, `ParseUint` with bit size 0, and a conversion inside a
function literal.

## False-Positive Boundary

Most conversions in real code are safe because of facts the rule can't
see: a count that is bounded by a configuration limit checked elsewhere, a
length that no real input reaches, a database identifier that is never
negative, or a value checked against a variable. A conversion written to
wrap on purpose, as in hashing, is reported too. Each needs a reasoned
suppression, a check the rule recognizes, or a wider type.

## Frequency And Classification

A read-only run over the 10 application modules under the monorepo's
`apps` and the 92 golib `go-*` modules reported 1,808 findings: 1,074 in
production code at 1,012 sites, 357 of them in the applications, and 734
in tests. The most common pairs are `int` to `uint32` (155), `uint32` to
`int` (148), `int` to `uint64` (131), `int64` to `uint64` (94), `int64` to
`int` (73) and `uint64` to `int` (68). Treating `int` as possibly 32 bits
wide adds the `uint32` and `int64` to `int` findings; following `ParseInt`
and `ParseUint` bit sizes, including `strconv.IntSize`, repeated field
reads and checks on a widened copy removed findings an earlier draft
reported.

Each production site falls into exactly one group, assigned by its source
line in this order:

| Group | Sites | What the sites do |
| --- | --- | --- |
| Reviewed for gosec | 74 | carry a `//nolint:gosec` or `// #nosec G115` comment from a past gosec run |
| Lengths | 208 | convert `len` or `cap`, or compare with one, for a wire format, a length prefix or a limit |
| Bit manipulation | 69 | shifts, masks, remainders and byte or rune extraction in encoders and hashes |
| Time | 47 | move durations and Unix times between signed and unsigned nanoseconds |
| Platform width | 214 | convert a fixed-width value to `int` or `uint`, which wraps only on a 32-bit target |
| Domain counters | 306 | counters, positions, versions, fencing tokens, limits and sizes between signed columns and unsigned domain types |
| Other | 94 | everything else, such as HTTP status codes and decimal exponents |

Six sites per group, 42 in all, were drawn at random (seed 6608) and
checked by hand against their callers, and every one is safe: the value is
bounded by validation the rule can't see, such as a check against a
configured limit or inside a parsing helper, by the domain, as for HTTP
status codes, or by deliberate truncation in an encoder. Separately, every
site found by a search for `strconv` parses, flags, environment reads and
JSON input within twelve lines before a conversion was checked, along with
the rate application's money scale and currency exponent conversions. That
search found the one real wrap: `track-rpc-benchmark` checks its
connection-count flag only for being positive before converting it to
`int32`, filed as DEVELOP-6656 under DEVELOP-4738. It affects only that
developer command. The rate application's scale conversion is still
reported, because its bound comes from `len` minus an index, which the rule
can't follow; its currency exponents are checked against constants and are
no longer reported. The 42 sampled sites and the input-driven sites are the
whole of the hand review; the other sites are classified only by group.

Each function's value ranges are computed once and reused, so the cost is
linear in the function's size for the values the conversions depend on,
plus a reachability walk for each field check. A function with forty
conditional increments of one counter has a fixture and finishes at once.
The rule loads no extra packages.

## Preset

Almost every finding is a conversion that is correct for every value the
program produces: the hand review found one low-impact true positive among
the sampled and input-driven sites, and none in the random sample of 42.
Reporting them by default would fail the correctness and suspicious bar,
so the rule is admitted to the opt-in `restriction` preset, enabled by
exact ID, with the correctness and suspicious categories, for a codebase
that wants every narrowing conversion checked or suppressed with a reason,
as gosec G115 does. A narrower default form was considered: a value from
`strconv.ParseInt` or `ParseUint` with a wider bit size converted straight
to a narrower type is almost always a defect. The corpus has no such site,
so no narrow form is admitted.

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
