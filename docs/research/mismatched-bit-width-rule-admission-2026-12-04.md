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

The rule reports a subtraction whose left operand is a positive integer
constant and whose right operand is a direct `math/bits` call of
`LeadingZeros8`, `LeadingZeros16`, `LeadingZeros32`, or `LeadingZeros64`,
when the constant differs from the function's width. The range is the whole
subtraction, and the help names the matching `bits.LenN` function.

`bits.LeadingZeros` takes a `uint`, whose width is 32 or 64 depending on the
target, so it is reported only for constants other than 32 and 64. A width
that refers to `bits.UintSize` is skipped for the same reason: go/types
evaluates it for the analysis platform, and a report must not depend on
where Glippy runs. Named constants, aliased imports, and parenthesized calls
count.

## Near Misses

These do not report, and each has a fixture: matching widths; `uint` forms
with 32 or 64; widths built from `bits.UintSize`; non-constant widths and
operands; addition and reversed operands; zero and negative constants;
`TrailingZeros`; look-alike methods and local functions.

## False-Positive Boundary

The result of a mismatched subtraction is never the operand's bit length. A
deliberate offset, such as placing a 32-bit value inside a 64-bit field,
should be written as an explicit offset or carry a reasoned suppression.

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
the ship application reported nothing. The rule is preventive.

Each binary expression costs a constant check before any call resolution, with
no extra package loading. The focused benchmark is
`BenchmarkMismatchedBitWidthPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change under the
[compatibility policy](../compatibility-policy.md).
