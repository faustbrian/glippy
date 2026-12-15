# Duplicate Call Argument Rule Admission, 2026-12-07

## Decision

Admit `duplicate-call-argument` to the `suspicious` preset as a types-tier
rule. It ports gocritic's `dupArg` check and reports the same
side-effect-free expression passed in the two positions of a comparison,
copy, search or replace call where that gives a fixed result. In test files
the receiver form, such as `x.Equal(x)`, is not reported. No fix is offered.

## Defect

`strings.HasPrefix(s, s)` is always true, `copy(a, a)` copies nothing,
`strings.Replace(s, old, old, -1)` replaces nothing and `v.Equal(v)` is always
true. Passing the same expression twice usually means one argument was copied
and not updated.

## Source

gocritic v0.15.0, `checkers/rules/rules.go`, function `dupArg`. The rule uses
the same function list: `copy`, `cmp.Compare`, `maps.Equal`, `math.Dim`,
`math.Max`, `math.Min`, `reflect.Copy`, `reflect.DeepEqual`,
`slices.Compare`, `slices.Equal`, the strings and bytes `Contains`,
`Compare`, `Equal`, `EqualFold`, `HasPrefix`, `HasSuffix`, `Index`,
`LastIndex`, `Split`, `SplitAfter`, `SplitN`, `SplitAfterN`, `Replace` and
`ReplaceAll`, and `go/types` `Identical` and `IdenticalIgnoreTags`, plus
`Equal`, `Equals`, `Compare` and `Cmp` methods called with their own
receiver.

## Contract

Functions are matched by package path and name through type information, so
import aliases are followed and same-named local functions are not reported.
Arguments are compared by their full gofmt rendering, so composite literals
are compared element by element, and must contain no call other than a
conversion or a pure builtin, and no channel receive. Calls that spread a
slice are skipped.

## Divergence

- In test files, an `Equal`, `Equals`, `Compare` or `Cmp` method called with
  its own receiver is not reported. The hit run found 27 such calls, all
  tests that check on purpose that a comparison is reflexive, which is
  correct code. The function forms, such as `reflect.DeepEqual(got, got)`,
  are still reported in tests. gocritic reports both.
- `image/draw.Draw` with the same destination and source is not reported,
  because drawing an image onto itself, for example to scroll it, is a valid
  in-place operation. gocritic reports it.

## Fixture

`internal/rulecatalog/gocritic_defects_test.go` follows gocritic's `dupArg`
testdata: positives for each function family, equal composite literals and a
receiver method, near
misses for different arguments, a call in the argument, different composite
literal arguments, a method that is not a comparison, a spread, a function value and
an in-place `draw.Draw`, and a test file where the receiver form is skipped
and the function forms are reported.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found 30 reports, all in test
files. 27 are deliberate reflexivity checks in the receiver form, no longer
reported. One compared two different composite literals whose shortened
printed forms matched, a false positive fixed by comparing the full
rendering. Two remain: a
`strings.Contains` of two equal constants used on purpose as an unreachable
guard, and a `strings.Replace` whose old and new strings are equal in a test
table of an application that is being reworked, so it is classified only.
No reports in non-test code. Seven golib module directories failed to load
from their local checkouts.

## Preset

`suspicious`: outside tests, a repeated argument to these calls gives a fixed
result that the code cannot have meant.
