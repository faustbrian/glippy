# Short Result Last Index Rule Admission, 2026-12-05

## Defect

Some standard library results are short on ordinary input.
`strings.Fields` of a blank line and `filepath.SplitList` of an empty
string return no elements, `strings.Split` of a string without the
separator returns one, and a `regexp.Regexp` Find method returns `nil` when
nothing matches. An end index on such a result panics on input that is
merely blank, unseparated or unmatched:

```go
parts := strings.Split(header, "=")
name := parts[len(parts)-2] // panics when header has no "="
```

This is the narrow form of `unchecked-last-index` from DEVELOP-6616.

## Sources

The `strings` documentation for `Fields`, `FieldsFunc`, `Split` and
`SplitAfter`, the `path/filepath` documentation for `SplitList`, the
`regexp` documentation ("A return value of nil indicates no match"), and
the Go specification on index expressions.

## Existing Coverage

`unchecked-split-index` reports constant indexes such as `parts[1]` on
split results. No Glippy rule, `go vet` analyzer or Staticcheck check
reports end indexes on these results; `unchecked-last-index` leaves them to
this rule.

## Contract

Within one top-level function, the rule reports `x[len(x)-k]` with a
constant `k` of at least 1 on a plain local slice last set, in a statement
whose block encloses the index with no loop body, branch, case or function
literal between them, from `strings` or `bytes` `Fields` or `FieldsFunc`,
from `strings` or `bytes` `Split` or `SplitAfter` when `k` is at least 2,
from `filepath.SplitList`, or from a `regexp.Regexp` method whose name
starts with `Find` and that returns a slice. It skips the index when the
function compares `len(x)`, a conversion of it, or `x` with `nil` between
the assignment and the index, or when the index sits in a range loop over
`x`. A `nil` check counts because a Find result is `nil` exactly when
nothing matched. It also skips the index when the split or matched input is
a plain variable that the function checks between its last assignment and
the index: with `strings` or `bytes` `Contains`, `Count`, `Index`,
`HasPrefix`, `HasSuffix` or `Cut`, by comparing it or its `TrimSpace` with
`""`, or by matching it with a `regexp.Regexp` `MatchString` or `Match`.
Such a check states what the input holds, although `Contains(s, sep)`
proves only one separator, so a deeper index after it is not reported
either.

## Near Misses

Each has a fixture: a `Split` result indexed at 1, which is never empty, a
`Fields` result whose length is checked, a `FindStringSubmatch` result
checked against `nil`, a `Split` result indexed at 2 after `Contains` on
its input, a `Fields` result after a `TrimSpace` check, a
`FindStringSubmatch` result after `MatchString`, and a `Fields` result
assigned in one branch only, which `unchecked-last-index` reports instead.
A `Split` whose input is checked and then reassigned is a positive.

## False-Positive Boundary

Input validated in another function, such as a line known to hold a word,
is not seen, and the index is reported. Slice bounds such as
`parts[:len(parts)-1]` are not reported.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, before and after input checks counted
as evidence. None of the 176 sites the earlier
`unchecked-last-index` contract reported, and none of the 45 outside tests,
has this shape, so the narrow form carries none of the broad rule's noise
and is admitted as preventive. `go-identity/oauth`, `go-identity/reference`
and `go-passkey` did not load in that checkout because of in-progress
cross-module changes.

## Preset

The rule joins the `suspicious` preset, which the `strict` and `pedantic`
profiles enable: these results are short on input that is ordinary, not
exceptional.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the standard library calls and variable identity.
It reads whole files, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. What a short result should do is a program decision.
