# Approximate Math Constant Rule Admission, 2026-12-04

## Defect

A float literal can approximate a constant the `math` package already names:

```go
area := 3.14159 * radius * radius
```

The literal loses precision that `math.Pi` keeps, and the reader has to
recognize the digits to know which value was meant. The `math` constants are
untyped and exact, so they fit any float expression. This is the Go form of
clippy's `approx_constant`, which added `EULER_GAMMA` and `GOLDEN_RATIO` in
Rust 1.99, recorded in the [clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept such literals, and no Glippy
rule covers them.

## Contract

The rule reports a decimal float literal, at its source range, when it
approximates one of the constants the `math` package declares: `E`, `Pi`,
`Phi`, `Sqrt2`, `SqrtE`, `SqrtPi`, `SqrtPhi`, `Ln2`, `Log2E`, `Ln10`, or
`Log10E`. It uses clippy's `is_approx_const` test unchanged:

- the literal, with digit separators removed, must be longer than a
  per-constant minimum length: 3 characters for `Pi`, 4 for `E`, and 5 for the
  rest, so `3.14` reports while `3.1` and `2.72` do not;
- it approximates the constant when the shortest decimal form of its value is
  itself longer than that minimum and is a prefix of the constant's shortest
  decimal form, which covers truncation such as `3.14159` but not `2.7100`,
  or when the constant rounded to the literal's number of
  fractional digits, zero-padded to the literal's length, equals the literal,
  which covers rounding such as `3.1416`.

A leading-dot literal such as `.69315`, which Rust cannot write, is compared
as `0.69315`, so it reports exactly when the zero-prefixed spelling does.

The minimum lengths come from clippy's table, where `GOLDEN_RATIO` maps to
`Phi`. `SqrtE`, `SqrtPi`, and `SqrtPhi` have no clippy counterpart and use the
common minimum of 5. Clippy's derived constants, such as `FRAC_PI_2` and `TAU`,
have no `math` declaration and are not recognized.

## Near Misses

These do not report, and each has a fixture: literals at or below the
minimum length (`3.1`, `2.72`, `1.618`, `1.414`, `0.693`), values that are
neither a prefix nor a rounding (`3.15`, `3.1417`, `2.719`), values whose
shortest form is too short (`2.7100`, `1.6100`), unrelated floats,
hexadecimal floats including the exact value of `math.Pi`, integer and imaginary literals, the named constant itself,
constant expressions such as `22.0 / 7`, and the digits inside a string.

## False-Positive Boundary

A report is a literal that matches the named constant to every digit it
writes, at a length clippy has used for years. A value that is meant to
differ from the constant, such as a published reference value in a test,
needs a reasoned suppression.

## Preset

The rule is admitted to the opt-in `style` preset with the style and
maintainability categories, matching the roadmap; clippy places the lint in
correctness because Rust code often uses it for a real computation. Through
the style group it joins the `strict` and `pedantic` profiles.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax: it visits float literals, skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Replacing the literal changes the value, which a test
expectation, a fixed-precision format, or an external contract may depend on.

## Frequency, Cost, And Dogfood

A read-only run of the implemented rule over the 10 application modules in
the external application codebase and the 254 reusable `go-*` modules reported
one literal: a full-precision `3.141592653589793` in a `go-geo` benchmark
test, which is `math.Pi` written out. That matches the catch-up prototype's
single hit and is a true positive with no false positives.

Each float literal costs one parse and at most eleven comparisons. The
focused benchmark is `BenchmarkApproximateMathConstantPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the style preset and does not change the default
preset or any existing rule, so it is a minor change.
