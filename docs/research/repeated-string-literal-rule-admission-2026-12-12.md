# Repeated String Literal Rule Admission, 2026-12-12

## Defect

A string written out in several places, such as a status, a key or a
header name, has to be changed in every place at once, and a typo in one
copy goes unnoticed. golangci-lint's goconst reports such strings, one
of the checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check counts repeated literals, and
no Glippy rule did.

## Contract

`repeated-string-literal` is a package rule. It counts string literals
of at least `min-length` characters, 3 by default, in the package's
non-test, non-generated files, in the contexts goconst counts by
default: the right side of assignments, operands of `==` and `!=`, case
clauses, return statements, and composite literal elements, keys and
values. It reports the first occurrence, by file path and position, of
each string with at least `min-occurrences`, 3 by default, with the
count, and names an existing constant declared with the same literal
value.

Differences from goconst: test files are not counted, where goconst
counts them unless `ignore-tests` is set; call arguments, numbers and
constant expressions are not counted, as in goconst's defaults; and
goconst's ignore lists have no counterpart.

## Near Misses

Fixtures cover a string below the length, call arguments, a `var`
declaration, a constant declaration and a constant expression, a
concatenation, test files, a generated file, and the occurrence and
length boundaries. Positive fixtures cover a string across assignments,
comparisons and returns, one across case clauses, returns and map keys
that a constant already holds, and a non-ASCII string counted in
characters.

## False-Positive And False-Negative Boundaries

A reported string is repeated. Whether a constant helps is a judgement:
short words such as "name", "type" or "unknown" often mean different
things in different places. Strings repeated across packages or only in
call arguments are missed.

## Preset, Tier And Fix

The rule joins `restriction`, rather than `pedantic` as the gap analysis
proposed, because so many repeats are coincidental. It needs types, as
package rules do, skips packages with type errors, supports Go 1.25 and
later, honors ordinary suppressions, and offers no fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 3,964 strings, 664 in the
private monorepo and 60 with an existing constant, led by "type",
"unknown", "name" and "https". Counting test files as goconst does
reported 19,526.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
