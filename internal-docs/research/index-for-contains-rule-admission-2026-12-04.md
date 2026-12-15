# Index For Contains Rule Admission, 2026-12-04

## Defect

Comparing an index with -1 or 0 only to learn whether a match exists hides
the intent behind arithmetic:

```go
if strings.Index(line, "#") != -1 {
	return
}
```

The standard library defines `strings.Contains(s, sub)` as
`strings.Index(s, sub) >= 0`, and `ContainsAny` and `ContainsRune` the same
way over `IndexAny` and `IndexRune`. The `bytes` package mirrors all three.
The call says what the comparison means. This is Staticcheck's S1003.

## Existing Coverage

Staticcheck S1003 reports the same shape. gofmt's `-s` simplification does
not touch it, and the modernize adapter's `stringscut` analyzer only
rewrites an index stored in a variable, such as `i := strings.Index(s, sub)`,
not a direct comparison. No Glippy rule covered it before this one.

## Contract

The rule reports a binary expression, at its source range, when its left
operand, after parentheses, is a call written as a selector on an imported
`strings` or `bytes` package of `Index`, `IndexAny` or `IndexRune`, and the
right operand is an integer constant where:

- `> -1`, `!= -1` and `>= 0` test for a match, reported as `Contains`;
- `== -1` and `< 0` test for no match, reported as `!Contains`.

The same table applies to `ContainsAny` and `ContainsRune`, and matches
Staticcheck's.

## Near Misses

These do not report, and each has a fixture: `> 0`, `>= -1`, `!= 0`,
`== 0`, `<= -1`, `> -2`, a comparison with a variable, the reversed form
`-1 != strings.Index(s, sub)`, `LastIndex` and `Count`, a local function
named `index`, methods named `Index` on a value and on a field, other
packages, a dot-imported `Index`, `len(s) >= 0`, and an index used in
arithmetic before the comparison.

## False-Positive Boundary

Every report is exactly the definition of the suggested function, so no
report is a false positive. The reversed form and dot imports are left out
to match Staticcheck and to keep the package qualifier for the fix.

## Preset

The form is readable but indirect, so the rule joins the `style` preset
with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the package and the constant. It visits
binary expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-contains` replaces the comparison with the package
qualifier as written, the `Contains` function name, and the original
parenthesized argument list, prefixed with `!` for the no-match tests.
The arguments are evaluated once, in the same order, as before. Comments
inside the argument list are kept; the fix is withheld when a comment
elsewhere in the comparison would be lost. A comparison whose result is
converted to a defined boolean type, such as `var f flag = strings.Index(s,
sub) >= 0`, is reported without a fix, because the call returns `bool`
and the untyped comparison result was what made the assignment compile.

A scratch program that evaluates every reported form on a grid of inputs,
including nil and empty slices, printed the same output before and after
`glippy lint --fix`, and the fixed program passed `go vet`.

## Frequency, Cost, And Dogfood

Staticcheck's S1003 fixtures produce the same 18 positives in Glippy. A
read-only run over 105 modules, the 12 under the external application
codebase and the reusable `go-*` modules, reported nothing; 103 modules
loaded, and 2 did not because their packages failed to load. Staticcheck
already runs in seven application lint configurations and 40 reusable
modules, which explains much of the zero. The rule is preventive.

Each visited node does constant work. The focused benchmark is
`BenchmarkIndexForContainsPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this rule does not
change default output or any existing rule. The curated strict and pedantic
profiles, which enable `style`, now include it. It is a minor change.
