# Compare For Equal Rule Admission, 2026-12-04

## Defect

`bytes.Compare` orders two byte slices. Comparing its result with zero only
to test equality uses an ordering function for an equality question:

```go
if bytes.Compare(got, want) != 0 {
	return errMismatch
}
```

`bytes.Equal(a, b)` is true exactly when `bytes.Compare(a, b) == 0`, treats
nil and empty slices alike in the same way, and states the intent. This is
Staticcheck's S1004.

## Existing Coverage

Staticcheck S1004 reports the same shape. gofmt's `-s` simplification and
the modernize adapter do not cover it, and no Glippy rule covered it before
this one.

## Contract

The rule reports a binary expression, at its source range, when the
operator is `==` or `!=`, the left operand, after parentheses, is a call of
`Compare` written as a selector on an imported `bytes` package, and the
right operand is an integer constant equal to zero, written as a literal or
a named constant.

## Near Misses

These do not report, and each has a fixture: `> 0`, `< 0`, `<= 0`, `== 1`,
a comparison with a variable, the reversed form `0 == bytes.Compare(a, b)`,
`strings.Compare`, `bytes.Index`, and a method named `Compare`.

## False-Positive Boundary

Every report is exactly the definition of `bytes.Equal`, so no report is a
false positive. The reversed form is left out to match Staticcheck.
Staticcheck also skips the `bytes` package itself and its external test
package; Glippy only reports calls written through an import of `bytes`,
which the `bytes` package cannot contain, and the external test package is
outside any repository Glippy lints.

## Preset

The form is correct but indirect, so the rule joins the `style` preset with
the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the package and the constant. It visits
binary expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-bytes-equal` replaces the comparison with the package
qualifier as written, `Equal`, and the original parenthesized argument list,
prefixed with `!` for `!=`. The arguments are evaluated once, in the same
order. Comments inside the argument list are kept; the fix is withheld when
a comment elsewhere in the comparison would be lost. A comparison whose
result is converted to a defined boolean type is reported without a fix,
because `bytes.Equal` returns `bool`.

The scratch equivalence program used for `index-for-contains` also covers
both forms of this rule, and printed the same output before and after the
fix.

## Frequency, Cost, And Dogfood

Staticcheck's S1004 fixtures produce the same 2 positives in Glippy. The
read-only run over the same 105 modules reported nothing; 103 modules
loaded, and 2 did not because their packages failed to load. The rule is
preventive.

Each visited node does constant work. The focused benchmark is
`BenchmarkCompareForEqualPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this rule does not
change default output or any existing rule. The curated strict and pedantic
profiles, which enable `style`, now include it. It is a minor change.
