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
nothing matched.

It also skips the index when the function checks the split or matched
input, a plain variable, before the index and on the branch where the
check holds, with no assignment to the input between the check and the
split. A check counts as the condition of an `if` statement, combined with
`&&` or `||` only where the combination still decides it, when the index
sits in the branch where the check holds, or after the `if` when its other
branch always returns, breaks, continues, panics or exits. It also counts
as the only expression of a `case` in a `switch` without a tag, when the
index sits in that case and no `fallthrough` from the case before reaches
it. Which check counts depends on the producer and on `k`:

- `Split` or `SplitAfter` with `k` of 2: `Contains`, `ContainsRune`,
  `HasPrefix`, `HasSuffix`, the `ok` result of `Cut`, or an `Index`,
  `IndexByte`, `IndexRune`, `LastIndex` or `LastIndexByte` result compared
  to be found, each with the same separator text, so `","` and `','` match,
  while a byte stands for one byte, so `0xC3` does not match `"Ã"`;
- `Split` or `SplitAfter` with any `k` of at least 2: `Count` of the same
  separator compared to be at least `k-1`;
- `Fields` with `k` of 1: `TrimSpace` of the input compared to differ from
  `""`;
- `filepath.SplitList` with `k` of 1: the input compared with `""` or its
  length compared to be at least 1;
- a `regexp.Regexp` Find method: `MatchString` or `Match` on the same
  regexp and the same input, and for a `FindAll` method only with `k` of 1.

An emptiness check of the input never counts for `Split` with `k` of at
least 2, because a non-empty input can lack the separator. For a
`FindSubmatch` or `FindStringSubmatch` result, a match is taken to give
every group, without comparing `k` with the pattern's group count.

## Near Misses

Each has a fixture: a `Split` result indexed at 1, which is never empty, a
`Fields` result whose length is checked, a `FindStringSubmatch` result
checked against `nil`, a `Split` result indexed at 2 after `Contains` on
its input, a `Split` result indexed at 2 after `IndexByte` with the same
separator as a byte, a `Split` result indexed at 3 after `Count` of at
least 2, a `Split` inside the branch where `Cut` succeeded, a `Fields`
result after a `TrimSpace` check, a `SplitList` result after a length
check, a `FindStringSubmatch` result after `MatchString`, and a `Fields`
result assigned in one branch only, which `unchecked-last-index` reports
instead, a `Split` in a tagless `switch` case on `Contains`, alone, joined
with `&&`, after an empty case, or holding the index itself, and a `Split`
of `"Ã"` after `ContainsRune` of `'Ã'`.

These are positives: a `Split` after `Contains` of another separator, a
`Split` in the branch where `Contains` failed, a `Split` indexed at 3 after
only `Contains`, a `Split` indexed at 2 after a non-empty check, a
`FindStringSubmatch` after `MatchString` on another regexp, a `Split`
whose input is checked and then reassigned, a `Split` in a case that lists
another expression too, one reached by `fallthrough`, also when the
`fallthrough` is labeled or followed by an empty statement, one in the `default`
case after the `Contains` case, one in a switch whose tag is the check or
which compares the check with a tag, and a `Split` of `"Ã"` after
`IndexByte` of the byte `0xC3`.

## False-Positive Boundary

Input validated in another function, such as a line known to hold a word,
is not seen, and the index is reported. Slice bounds such as
`parts[:len(parts)-1]` are not reported.

## Frequency And Dogfood

The latest read-only run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and found no
reports, before and after a check in a tagless `switch` case counted as
evidence. An earlier run over the 12 application monorepo modules, the 139
top-level golib modules and Glippy also found none, before and after input
checks counted as evidence and after that evidence became
producer-specific. None of the
176 sites the earlier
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
