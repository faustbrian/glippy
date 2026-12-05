# Window Without Order Rule Admission, 2026-12-05

## Defect

Window functions that depend on row position read the order of rows inside
their window. PostgreSQL computes them over the window's rows "in the order
specified by the window definition's ORDER BY", and without one the rows are
"processed in an unspecified order"
([Window Function Processing](https://www.postgresql.org/docs/current/tutorial-window.html),
[Window Functions](https://www.postgresql.org/docs/current/functions-window.html)).
`row_number() OVER ()` or `lag(x) OVER (PARTITION BY a)` therefore numbers
and picks rows arbitrarily, and the result changes with plans and data. The
ranking functions behave differently but are no better: without ORDER BY
every row of a partition is a peer, so `rank()` and `dense_rank()` return 1,
and `percent_rank()` and `cume_dist()` return the same value, for every row.

`window-without-order` reports row_number, ntile, lag, lead, first_value,
last_value, nth_value, rank, dense_rank, percent_rank, or cume_dist whose
OVER window has no ORDER BY.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not inspect window definitions. PostgreSQL accepts
both shapes.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, skips
scripts the scanner marks incomplete, and walks every query level. For each
call of a listed function with an OVER window, it looks for ORDER BY in the
window, then in the named window it refers to, as in `OVER w` or
`OVER (w ROWS ...)`, following references through the level's WINDOW clause.
A call is reported when the chain ends without ORDER BY. A reference to a
name the WINDOW clause does not define, or a chain that loops, is not
resolved and not reported; PostgreSQL rejects both.

Positional functions are reported with `<name>() has a window without ORDER
BY, so it assigns values in arbitrary row order`; ranking functions with
`... so every row is a peer and gets the same value`. Aggregates used as
window functions, such as `sum(x) OVER ()`, and calls without OVER are not
reported.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports an sqlc constant with `row_number() OVER ()`, every positional and
ranking function over an empty window, a PARTITION BY window, a named
window, a parenthesized reference, and a named window that builds on another
window without ORDER BY. Its near misses are windows with ORDER BY directly,
through a named window, through a chain of two references, and through a
referenced window under an added PARTITION BY, an undefined window name, an
aggregate over an empty window, `count(*)`, a call without OVER, a cyclic
reference, and an unterminated literal.

## False-Positive Boundary

For the positional functions a report is an arbitrary result. The one
benign use is a window that holds a single row, which the rule cannot know,
and the fix of adding ORDER BY costs nothing. For the ranking functions a
report is a constant column, which is never what `rank()` is written for.
An ORDER BY that leaves ties is accepted, which is a false negative.

## Preset

The rule joins the opt-in `suspicious` preset with the suspicious category,
as the ticket's determinism candidates propose. Adding it to the default
preset would change adoption under the
[compatibility policy](../compatibility-policy.md).

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: the order to number by is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in `~/Developer/mono/apps`
and the 138 `~/Developer/golib` go-* modules, test files included. Outside
tests the query source helper finds 1,807 constant SQL texts there, 172 of
them sqlc query constants.
It reported nothing: no positional or ranking window function in these
texts runs over an unordered window. The rule is preventive. go-passkey's and
go-identity/oauth's test packages did not type-check in the local checkouts
and were not analyzed.

Each call costs a walk along its window references, at most the number of
named windows of its level.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
