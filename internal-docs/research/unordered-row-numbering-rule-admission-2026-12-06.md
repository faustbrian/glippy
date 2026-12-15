# Unordered Row Numbering Rule Admission, 2026-12-06

## Defect

`row_number()` and `ntile(n)` number rows in the order of their window.
With neither PARTITION BY nor ORDER BY, as in `row_number() OVER ()`, the
window is the whole result in arrival order, and PostgreSQL leaves that
order unspecified
([Window Function Processing](https://www.postgresql.org/docs/current/tutorial-window.html),
[Window Functions](https://www.postgresql.org/docs/current/functions-window.html)).
Which row gets which number changes with plans, parallel workers, and data
growth. Code that reads the number as a position, such as a rank shown to a
user or a page boundary, then gets different answers between runs.

`unordered-row-numbering` reports `row_number()` or `ntile()` whose OVER
window has neither PARTITION BY nor ORDER BY.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not inspect window definitions.
[window-without-order](window-without-order-rule-admission-2026-12-05.md)
reports these functions over a partitioned window without ORDER BY and
leaves this form to this rule.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, skips
scripts the scanner marks incomplete, and walks every query level. For each
`row_number()` or `ntile()` call with an OVER window, it follows the window's
references through the level's WINDOW clause, as window-without-order does,
and reports the call when the window and every window it builds on have
neither PARTITION BY nor ORDER BY. A reference to an undefined name or a
cyclic chain is not resolved and not reported; PostgreSQL rejects both.

The message is `<name>() over a window with neither PARTITION BY nor ORDER BY
numbers rows in arbitrary order`.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports an sqlc constant with `row_number() OVER ()`, the staging insert
below, `ntile()` over a named empty window, and `row_number()` over a copied
empty window with a frame. Its near misses are windows with ORDER BY or
PARTITION BY, directly and through a named window, `lag()` and `rank()` over
an empty window, which window-without-order owns, `row_number()` without
OVER, an undefined window name, an aggregate over an empty window, a cyclic
reference, and an unterminated literal.

## False-Positive Boundary

Arbitrary numbering is sometimes the intent. `INSERT INTO staging_ids SELECT
row_number() OVER (), payload FROM staging` gives each copied row a unique
number and never reads it as a position, and that code is correct. The rule
cannot tell such a use from a number read as a position, so it reports both.

## Preset

Because a report can be correct code, the rule is not admitted to
`suspicious`. It joins the opt-in `restriction` preset with the suspicious
category, for teams that want every number to have a stated order. The
partitioned form stays in suspicious under window-without-order, since
numbers that restart per partition are read per group, which needs an order.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: the order to number by is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 92 `~/Developer/golib` go-* module roots, test files included.
It reported nothing. go-passkey's test package did not type-check in the local
checkout and was not analyzed.

Each call costs a walk along its window references, at most the number of
named windows of its level.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset. Bare `row_number()` and `ntile()` windows move out of
window-without-order, which is unreleased, so no released rule changes.
