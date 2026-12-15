# Mismatched Bit Width Rule Admission, 2026-12-04

## Defect

Bit length is often computed by subtracting leading zeros from the width:

```go
length := 64 - bits.LeadingZeros32(value)
```

That is correct only when the width matches the function. Here the result is
32 too large, typically because `value` changed from `uint64` to `uint32` and
only the function name was updated. This is the Go form of clippy's
`mismatched_bit_width_type` (Rust 1.99, suspicious), recorded in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler accepts the arithmetic, and neither `go vet` nor Staticcheck
compares the constant with the function's width. No Glippy rule covers it.

## Contract

The rule reports a subtraction whose left operand is a standard width, 8,
16, 32, or 64, built from integer literals, arithmetic, and constants of the
analyzed package whose own explicit initializers are built the same way, such
as `64`, `2*32`, or `wide` after `const wide = 64`, and whose right operand is a direct `math/bits` call of
`LeadingZeros`, `LeadingZeros8`, `LeadingZeros16`, `LeadingZeros32`, or
`LeadingZeros64`, when the width differs from the function's width. The range
is the whole subtraction, and the help names the matching `bits.LenN`
function.

A report must not depend on where Glippy runs. go/types evaluates constants
for the analysis target, so `bits.UintSize`, `strconv.IntSize`, a local
constant derived from them, `32 << (^uint(0) >> 63)`, and `unsafe.Sizeof`
all change with the word size. The rule therefore follows only constants
declared in the analyzed package with an explicit literal initializer, never
constants from other packages, `iota` sequences, or constants that repeat an
earlier specification implicitly; a cycle guard stops at malformed constant
cycles.
`bits.LeadingZeros` takes a `uint`, whose width is 32 or 64 depending on the
target, so it is reported only for widths 8 and 16. Aliased and dot imports
and parenthesized calls count.

## Near Misses

These do not report, and each has a fixture: matching widths; `uint` forms
with 32 or 64; widths built from `bits.UintSize`, `strconv.IntSize`, a
word-size shift idiom, `unsafe.Sizeof`, or an `iota` sequence; non-standard
widths such as 48 and 128; non-constant widths and operands; addition and
reversed operands; zero and negative constants; `TrailingZeros`; look-alike
methods, local functions, and function values.

## False-Positive Boundary

The result of a mismatched subtraction is never the operand's bit length.
One deliberate idiom also matches: the bit length of a multi-word value, such
as `64 - bits.LeadingZeros32(high)` for the high word of a 64-bit value. It
needs a reasoned suppression, and the help text says so. Restricting widths
to the standard sizes keeps wider multi-word forms such as `128 -
bits.LeadingZeros64(high)` out of the rule. Our code has no instance of either
form.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `math/bits` and constant values. It visits
binary expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether the width or the operand type is wrong is a
program decision; the help points at `bits.LenN`, which removes the
arithmetic entirely.

## Frequency, Cost, And Dogfood

Our code has one `N - bits.LeadingZerosN` subtraction, in `go-authentication`,
and its widths match. Running the implemented rule on `go-authentication` and
one application reported nothing. The rule is preventive.

Each binary expression costs a constant check before any call resolution, with
no extra package loading. The focused benchmark is
`BenchmarkMismatchedBitWidthPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change under the
[compatibility policy](../../docs/compatibility-policy.md).
