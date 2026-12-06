# impossible-comparison: Staticcheck SA4003 Widening

## Decision

Widen `impossible-comparison` in the default `correctness` preset to two
shapes from Staticcheck v0.8.2's SA4003 test package that it left out:

- comparisons against package `math`'s sized integer limits, such as
  `u8 > math.MaxUint8` or `i8 >= math.MinInt8`;
- comparisons on a value whose type is a type parameter, such as
  `x < 0` for `T uint8 | uint16`.

The rule follows the 2026-08-13 admission record otherwise.

## Why It Stays Sound

The rule treated every constant whose defining syntax it could not read as
possibly architecture-sized, which covered all of package `math`. Only
`math.MaxInt`, `math.MinInt` and `math.MaxUint` depend on the target; the
twelve sized limits from `MaxInt8` to `MaxUint64` have one value on every
architecture, so they are now read as plain constants.

For a type parameter, the extremes span every term its constraint names,
across embedded constraints. That set can only be wider than the real type
set, so a comparison whose result is fixed over it is fixed for every
instantiation. A term that is not an integer, such as `float64`, leaves the
comparison unreported, and an architecture-sized term such as `uint`
removes the upper bound.

## Fixture

`internal/rulecatalog/impossible_comparison_test.go` adds the sized math
limits as positives, with `u16 > math.MaxUint8`, `u8 >= math.MaxUint8`,
`i8 <= math.MinInt8`, `i > math.MaxInt32`, `i > math.MaxInt` and
`u > math.MaxUint` as near misses. Type-parameter positives cover a
two-size union, `~uint8`, two named `uint8` types, an embedded interface,
a `uint` term for the lower bound and a generic struct field; near misses
cover mixed signedness, a float term, a wider bound across sizes and the
missing upper bound of `uint`.

## Remaining Divergence From SA4003

Over Staticcheck's 37 test cases, glippy now reports 31.

- Four cases compare with `>=` against a maximum or `<=` against a
  minimum, such as `u8 >= math.MaxUint8`. Those can be true, so they are
  equality checks in disguise, not constant results; this rule reports
  only comparisons whose result cannot change.
- Two cases compare `int` and `uint` with `math.MaxInt64` and
  `math.MaxUint64`, which are fixed only on 64-bit targets. The rule keeps
  architecture-sized types unbounded.

glippy also reports `u8 <= k` for a local `const k = 255`, which is always
true and which Staticcheck v0.8.2 leaves out.
