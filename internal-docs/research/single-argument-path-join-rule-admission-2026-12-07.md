# Single Argument Path Join Rule Admission, 2026-12-07

## Decision

Admit `single-argument-path-join` to the `suspicious` preset as a types-tier
rule. It ports the `filepath.Join` case of gocritic's `badCall` check and
reports `filepath.Join` or `path.Join` called with exactly one argument that
is not spread. No fix is offered.

## Defect

With one argument, `Join` joins nothing and only cleans the path, so a call
written to build `dir/name` has lost its other elements.

## Source

gocritic v0.15.0, `checkers/rules/rules.go`, function `badCall`, pattern
`filepath.Join($_)`. gocritic's other `badCall` patterns are covered by
`zero-replace-count` and `append-no-values`.

## Divergence

`path.Join` is checked too, because it behaves the same way.

## Fixture

`internal/rulecatalog/gocritic_defects_b_test.go`: positives for
`filepath.Join` and `path.Join`; near misses for two arguments, a spread
slice, no arguments, `Clean` and a same-named method.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found no reports. Seven golib module directories failed to load from
their local checkouts.

## Preset

`suspicious`: a one-argument `Join` does not do what a join is written for;
`Clean` states the intent when cleaning is meant.
