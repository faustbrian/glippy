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
constant. It reports a constant index into:

- the call itself, as in `strings.Split(s, sep)[1]`; or
- a variable whose last assignment before the index, in the same function
  and outside nested function literals, is such a call. An assignment counts
  from the end of its statement, so in `parts = strings.Split(parts[1], ",")`
  the index reads the earlier value of `parts`.

The smallest reported index is 1 for the split functions, which return at
least one part for a non-empty separator and a non-zero count, and 0 for the
fields functions, a constant empty separator and a constant zero count.

An index is not reported when, between the variable's last assignment and
the index, the variable is passed to `len`, `cap`, or any other function; a
call inside the assigning statement itself checks the earlier value, not the
new one. It is also not reported when, earlier in the function, a `strings`
or `bytes` `Contains`, `Count`, `Index`, or `LastIndex` call searches the
same input for the same separator, whether or not it guards the index. Inputs and separators match by the variables they
name, so a shadowed variable does not match, and by their operators, slice
bounds, and call nesting, so `line[1:]` does not match `line[:1]`. Slice
expressions are not checked.

## Near Misses

These do not report, and each has a fixture: a length or capacity check
before the index, in a guard clause or an `&&` chain; index 0 of a split
result; constant input; a result passed to a validator; a variable reassigned
from something else, including a `:=` redeclaration; dynamic and `len`-based
indexes; a closure that checks the length itself; a `[1:]` slice; and
`strings` and `bytes` `Contains`, `Count`, `Index`, and `LastIndex` searches
for the separator, with the capacity check and the `Count` search each in a
fixture of their own; and a variable re-split from its own checked element.
Positive fixtures also cover a result logged after the index, a `var` declared before the split, a variable reassigned from another
split, a shadowed input, an empty separator, a zero count, the `bytes` fields
functions, an index on the left of an assignment, a function literal,
parentheses, a named constant index, a variable re-split from a call that
takes its earlier value, and searches whose input differs from the split's
input only in slice bounds, an operator, call nesting, or a spread argument.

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

Over the external application codebase's applications and the reusable `go-*`
modules, the rule reports 7 production and 18 test sites, matching the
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

## Promotion Evidence, 2026-12-12

DEVELOP-6724 checks the bar this record sets: reports in real code must
be mostly unvalidated input. A read-only run on 2026-12-12 over 248
Golib modules, seven of which did not load, and nine private application
modules reports 95 sites, 83 in test files on fixture input and 12 in
production code, none of them unvalidated input. Five index fields of
the trusted Unicode data file in `go-ecma-regexp`'s generator, one
splits a lexical value `go-xsd` validated, one indexes comment fields
that always start with a marker, the JWT claims decoder runs after
`inspectCompactJWT` checked the token's structure, and four index a
captcha reference that `ParseCaptchaEvidenceRef` validated first. The
rule stays in `nursery`; the shortfall is that it cannot see validation
done by another function.
