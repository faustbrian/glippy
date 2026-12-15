# Reversed Search Arguments Rule Admission, 2026-12-07

## Decision

Admit `reversed-search-arguments` to the opt-in `restriction` preset as a
types-tier rule. It ports gocritic's `argOrder` check and reports a strings or
bytes `HasPrefix`, `HasSuffix`, `Contains`, `TrimPrefix`, `TrimSuffix` or
`Split` call whose first argument is a constant written in place and whose
second is not constant. No fix is offered.

## Defect

`strings.HasPrefix("https://", url)` asks whether the literal starts with the
variable, which is false for almost every url; the arguments were meant the
other way round.

## Source

gocritic v0.15.0, `checkers/rules/rules.go`, function `argOrder`: the first
argument must be a constant or a constant byte slice and not an identifier,
and the second must not be constant.

## Contract

Functions are matched by package path and name through type information. A
constant written in place is a constant expression other than a bare
identifier, or a conversion of a constant to a slice type such as
`[]byte("GET ")`. A named constant in the first position, unqualified or
qualified by its package such as `http.MethodGet`, is not reported.

## Fixture

`internal/rulecatalog/gocritic_defects_b_test.go` follows gocritic's
`argOrder` testdata: positives for each function, a byte conversion and a
character set; near misses for the right order, a named constant, two
constants, two variables, an unlisted function, a composite literal and a
function value.

## Hit Run

One capped, sequential run over the applications of the external application
codebase and 253 golib module directories found 16 reports. All are correct
code: 15 test whether one character or short value belongs to a literal set,
such as `strings.Contains("0123456789", digit)`, and one checks on purpose
whether input is a prefix of a longer constant sequence. No defects were
filed. Seven golib module directories failed to load from their local checkouts.

## Preset

`restriction`: every report in the corpus is the correct set-membership
idiom, which reads the same as the swapped form, so the rule cannot be in a
default-reachable preset.
