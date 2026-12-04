# Unchecked Split Index Rule Admission, 2026-12-04

## Defect

`strings.Split` returns one element when the separator is missing, and
`strings.Fields` returns none for blank input:

```go
token := strings.Split(header, " ")[1]
```

On a malformed header this panics with an index out of range. Input from a
request, a file, or a carrier is exactly where the separator can be missing.
This is the Go form of clippy's `indexing_slicing` and GHC's
`-Wincomplete-uni-patterns`, ranked tenth in the
[strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler and `go vet` accept constant indexes into slices of unknown
length. Staticcheck does not track split results, and no Glippy rule does.

## Contract

The rule tracks `strings` and `bytes` `Split`, `SplitN`, `SplitAfter`,
`SplitAfterN`, `Fields`, and `FieldsFunc` calls whose input is not a
constant. It reports a constant index, at least 1 for the split functions,
which always return one element, and at least 0 for the fields functions,
into:

- the call itself, as in `strings.Split(s, sep)[1]`; or
- a local variable assigned once from such a call, in the same function,
  outside nested function literals.

An index is not reported when, earlier in the function, a `len` or `cap`
call on the variable or a `strings` or `bytes` `Contains`, `Count`, `Index`,
or `LastIndex` call on the same input and separator appears, whether or not
it guards the index. A variable passed to another function or reassigned is
not followed.

## Near Misses

These do not report, and each has a fixture: a length check before the
index, in a guard clause or an `&&` chain; index 0 of a split result;
constant input; a result passed to a validator; a reassigned result; dynamic
and `len`-based indexes; a closure that checks the length itself; slices of a
result; and `strings.Contains` and `strings.Index` checks for the separator.

## False-Positive Boundary

The rule cannot see validation that happened elsewhere or input that is
trusted by construction. The dogfood run below shows that such cases are most
of the reports today, so the rule is admitted to the `nursery` preset.

## Preset

The rule joins the opt-in `nursery` preset with the correctness and
suspicious categories, as the roadmap requires when false positives are
uncertain. Promotion needs evidence that reports in real code are mostly
unvalidated input.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the `strings` and `bytes` functions,
constants, and local variables. Source order within one function is enough
for its coarse check, so it does not request a CFG. It visits function
declarations and literals, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. How to handle malformed input is a program decision;
`strings.Cut` is the usual replacement.

## Frequency, Cost, And Dogfood

Over the private application monorepo's applications and the reusable `go-*`
modules, the rule reports 7 production and 14 test sites, matching the
survey's expectation of about zero true hits. The production sites are safe:
five index fields of the trusted Unicode data file in `go-ecma-regexp`'s code
generator, one splits a lexical value that `go-xsd` validated first, and one
indexes the fields of a comment text, which always starts with a comment
marker. The `Contains` exclusion came from this run and removed a location
reader that checks for the separator before splitting. No defect is filed.

Each function costs two walks over its body. The focused benchmark is
`BenchmarkUncheckedSplitIndexPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the nursery preset and does not change the
default preset or any existing rule, so it is a minor change.
