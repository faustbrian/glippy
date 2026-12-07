# Duplicate Call Argument Rule Admission, 2026-12-07

## Decision

Admit `duplicate-call-argument` to the `suspicious` preset as a types-tier
rule. It ports gocritic's `dupArg` check and reports the same
side-effect-free expression passed in the two positions of a comparison,
copy, search or replace call where that gives a fixed result. Test files are
not checked. No fix is offered.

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
`ReplaceAll`, `go/types` `Identical` and `IdenticalIgnoreTags`, and
`image/draw` `Draw`, plus `Equal`, `Equals`, `Compare` and `Cmp` methods
called with their own receiver.

## Contract

Functions are matched by package path and name through type information, so
import aliases are followed and same-named local functions are not reported.
Arguments are compared by their printed form and must contain no call other
than a conversion or a pure builtin, and no channel receive. Calls that
spread a slice are skipped.

## Divergence

Test files are not checked. The hit run found every report in tests that call
`x.Equal(x)` or `x.Compare(x)` on purpose to check that a comparison is
reflexive, which is correct code. gocritic reports those.

## Fixture

`internal/rulecatalog/gocritic_defects_test.go` follows gocritic's `dupArg`
testdata: positives for each function family and a receiver method, near
misses for different arguments, a call in the argument, a method that is not
a comparison, a spread, a function value, and a test file.

## Hit Run

One capped, sequential run over the applications of the private application
monorepo and 253 golib module directories found 30 reports, all in test
files: reflexivity checks on value types and one replace call in a test
table. After test files were excluded, no reports remain. Seven golib module
directories failed to load from their local checkouts.

## Preset

`suspicious`: outside tests, a repeated argument to these calls gives a fixed
result that the code cannot have meant.
