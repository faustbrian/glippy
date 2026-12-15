# Index At Length Rule Admission, 2026-12-07

## Decision

Admit `index-at-length` to the `suspicious` preset as a types-tier rule. It
ports gocritic's `offBy1` check for `x[len(x)]` and reports an index
expression whose index is `len` applied to the indexed expression itself,
when that expression is a slice or a string with no side effects. No fix is
offered.

## Defect

The valid indexes of a slice or string run from 0 to `len(x)-1`, so
`x[len(x)]` is out of range for every value of `x` and panics whenever it
runs. It is almost always an off-by-one for the last element.

## Source

gocritic v0.15.0, `checkers/rules/rules.go`, function `offBy1`, matches
`$x[len($x)]` for pure slice expressions. Its other `offBy1` patterns, a
`strings.Index` or `bytes.Index` result used as a slice bound, are already
covered by `negative-search-bound` (suspicious) and `unchecked-index-bound`
(restriction), so this rule does not repeat them.

## Contract

- The index is a direct call of the predeclared `len` with one argument that
  prints the same as the indexed expression.
- The indexed expression is a slice or a string. gocritic checks slices
  only; strings panic the same way, so they are included. Maps are excluded,
  because `m[len(m)]` is a valid lookup. Arrays are excluded because the
  compiler rejects a constant out-of-range index, and type parameters are
  excluded.
- The indexed expression contains no call other than a type conversion or a
  pure builtin, and no channel receive, so both evaluations give the same
  slice.

## Fixture

`internal/rulecatalog/gocritic_defects_test.go` follows gocritic's
`offBy1` testdata. Positives: a slice parameter, a parenthesized `len`
argument, a string, a field path, a map element
keyed by a composite literal, and an assignment target. Near misses:
`len(x)-1`, a call in the indexed expression, a map, an array, a different
slice in `len`, `cap`, and a type parameter.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found no reports. Seven golib
module directories failed to load from their local checkouts.

## Preset

`suspicious`: every report is an index that panics whenever it runs.
