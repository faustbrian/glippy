# Manual Bit Length Rule Admission, 2026-12-04

## Defect

Code sometimes computes a bit length by subtracting a leading-zero count from
the operand width:

```go
width := 8 - bits.LeadingZeros8(value)
```

`math/bits` defines `LeadingZeros8(x)` as `8 - Len8(x)`, so the expression is
`bits.Len8(value)` spelled indirectly. The indirection hides the intent and
invites a width mistake when the operand type changes. This is the Go form of
clippy's `manual_bit_width` (Rust 1.99), recorded in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the expression, and no Glippy
rule covers it. A subtraction whose width differs from the operand width is a
different defect, left to the planned `mismatched-bit-width` rule.

## Contract

The rule reports a subtraction, at its source range, when:

- the right operand is a direct call of `bits.LeadingZeros8`,
  `LeadingZeros16`, `LeadingZeros32`, or `LeadingZeros64` written through a
  package qualifier that resolves to `math/bits`, and the left operand is a
  constant equal to that function's width, written only with literals,
  operators, parentheses, and conversions; or
- the right operand is a direct `bits.LeadingZeros` call and the left operand
  is the `bits.UintSize` constant itself.

Named constants do not count for the fixed widths. Their value can depend on
the target platform, as `bits.UintSize` and `strconv.IntSize` do, or on
build-tagged declarations, so `bits.UintSize - bits.LeadingZeros64(x)` equals
`bits.Len64(x)` only on 64-bit targets and the safe fix would change behavior
elsewhere. For `LeadingZeros` on `uint`, only `bits.UintSize` counts, because
a literal 32 or 64 equals the `uint` width only on some platforms.

## Near Misses

These do not report, and each has a fixture: a width that differs from the
operand width, a literal 32 or 64 with `bits.LeadingZeros`, a variable width,
a named constant width, `bits.UintSize` or `strconv.IntSize` with a fixed-width
function, a `len` of an array,
reversed operands, addition, a count stored in a variable first, look-alike
methods and local functions, `TrailingZeros8`, `OnesCount32`, and an existing
`bits.Len8` call. In `8 - bits.LeadingZeros8(x) - 1 + 1 - 8`, only the exact
inner subtraction reports.

## Fix

A safe fix replaces the subtraction with `<qualifier>.LenN(<operand>)`,
keeping the import name the code already uses. The replacement is exact for
every input, because the standard library defines each leading-zero count as
the width minus the bit length; a fixture checks that identity over every
8-bit and 16-bit value and boundary values for the wider widths. Both forms
evaluate the operand once and have type `int`. The fix is withheld when the
subtraction holds a comment outside the operand, which the replacement would
discard; a comment inside the operand is kept in the replacement.

## Preset

The rule is admitted to the opt-in `style` preset with the style and
maintainability categories, matching the roadmap. Through that group it joins
the `strict` and `pedantic` profiles, as other style rules do.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the `math/bits` functions and constant values.
It visits binary expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run of the implemented rule over the 10 application modules in
the external application codebase and the 254 reusable `go-*` modules, 3,332
packages and 16,017 files, reported nothing. Packages that failed to load in
62 modules were skipped, as the rule skips any package with type errors. The
catch-up prototype's one syntactic hit,
`(len(encoded)-index-1)*8 + 8 - bits.LeadingZeros8(value)`, is not a match:
it parses as `(... + 8) - bits.LeadingZeros8(value)`, so the width is not the
subtraction's left operand, and the expression is a total bit count across
several bytes rather than one value's bit length. clippy's lint has the same
boundary. The rule is preventive and has no current hits in our code.

Each visited subtraction does constant work, with no extra package loading.
The focused benchmark is `BenchmarkManualBitLengthPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the style preset and does not change the
default preset or any existing rule, so it is a minor change.
