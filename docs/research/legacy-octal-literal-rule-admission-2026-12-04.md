# Legacy Octal Literal Rule Admission, 2026-12-04

## Defect

An integer literal with a bare leading zero is octal:

```go
const mode = 0644
limit := 0100 // sixty-four, not one hundred
```

Since Go 1.13 octal literals can say so with `0o`. The legacy spelling reads
like a padded decimal number, so `0100` is easy to misread as one hundred.
[100 Go Mistakes #17](https://100go.co/#creating-confusion-with-octal-literals-17)
recommends `0o` for every octal literal. gofumpt rewrote these literals, but
Glippy's formatter preserves numeric spelling and replaces gofumpt, so the
rewrite no longer runs in migrated repositories. This is rank 4 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler and `go vet` accept the spelling, Staticcheck does not report
it, and Glippy's `non-octal-file-mode` covers the reverse mistake, a decimal
file mode. No Glippy rule reports a legacy octal literal.

## Contract

The rule reports an integer literal, at its source range, whose spelling
starts with `0` followed by a digit `0` to `7` or an underscore, such as
`0644`, `00`, `0_600`, or `01_755`.

## Near Misses

These do not report, and each has a fixture: `0`, `0o` and `0O` literals
including `0o_600`, hexadecimal and binary literals in either case,
floating-point literals including `00.5`, `09.5`, and `0e1`, imaginary
literals including `0123i` and `0_7i`, which Go reads as decimal, decimal literals with
underscores, strings, and runes.

## False-Positive Boundary

Every report is an octal literal by the language definition, so the rule
has no false positives. A spelling copied from an external specification can
keep a reasoned suppression.

## Preset

The rule joins the `style` preset with the style category, as the survey
recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits basic literals, skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-0o-prefix` replaces the leading `0` with `0o`, which keeps
the value: `0644` becomes `0o644` and `0_600` becomes `0o_600`, both valid Go.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported, as
the survey estimated, 21 production and 17 test literals in the libraries and
40 test literals in the applications. The production hits are file modes in
the `go-identity` reference baseline command; the test hits are file modes in
track, identity, postal, and location tests and in `go-identity`. Every hit
is a real legacy octal literal, and the fix rewrites each one safely.

Each literal costs a constant check with no type information. The focused
benchmark is `BenchmarkLegacyOctalLiteralFileAnalysis`.

## Compatibility

This is a new rule in the style preset and does not change the default
preset or any existing rule, so it is a minor change. The `style` preset is
not part of the default preset; the curated strict and pedantic profiles,
which enable `style`, now include the rule, so repositories on those profiles
see new warnings.
