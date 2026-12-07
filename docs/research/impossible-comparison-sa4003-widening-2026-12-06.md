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
comparison unreported.

## Fixture

`internal/rulecatalog/impossible_comparison_test.go` adds the sized math
limits as positives, with `u16 > math.MaxUint8`, `u8 >= math.MaxUint8`,
`i8 <= math.MinInt8`, `i > math.MaxInt32`, `i >= math.MaxInt` and
`p > math.MaxUint` for a `uintptr` as near misses, and `math.MaxInt`,
`math.MinInt`, `math.MaxUint`, `math.MaxInt64` and `math.MaxUint64`
compared with `int` and `uint` as positives. Type-parameter positives cover a
two-size union, `~uint8`, two named `uint8` types, an embedded interface,
a `uint` term for the lower bound and a generic struct field; near misses
cover mixed signedness, a float term and a wider bound across sizes.

## Architecture-Sized Types

`int`, `uint` and `uintptr` now use their 64-bit extremes. On a 32-bit
target a comparison with a 64-bit bound such as `math.MaxInt64` does not
compile, so wherever the comparison compiles its result is the one the
64-bit extremes give. `math.MaxInt` and `math.MinInt` compared with an
`int`, and `math.MaxUint` compared with a `uint`, are that type's limit on
every target, so `i > math.MaxInt` is reported too. `math.MaxUint` with a
`uintptr` is not, because the language does not tie the two sizes.

## Remaining Divergence From SA4003

Over Staticcheck's 37 test cases, glippy now reports 33. The four it
leaves out compare with `>=` against a maximum or `<=` against a
minimum, such as `u8 >= math.MaxUint8`. Those can be true, so they are
equality checks in disguise, not constant results; this rule reports
only comparisons whose result cannot change.

glippy also reports `u8 <= k` for a local `const k = 255`, which is always
true and which Staticcheck v0.8.2 leaves out.
