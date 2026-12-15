# Window Without Order Rule Admission, 2026-12-05

## Defect

Window functions that depend on row position read the order of rows inside
their window. PostgreSQL computes them over the window's rows "in the order
specified by the window definition's ORDER BY", and without one the rows are
"processed in an unspecified order"
([Window Function Processing](https://www.postgresql.org/docs/current/tutorial-window.html),
[Window Functions](https://www.postgresql.org/docs/current/functions-window.html)).
`row_number() OVER (PARTITION BY a)` or `lag(x) OVER ()` therefore numbers
and picks rows arbitrarily, and the result changes with plans and data. The
ranking functions behave differently but are no better: without ORDER BY
every row of a partition is a peer, so `rank()` and `dense_rank()` return 1,
and `percent_rank()` and `cume_dist()` return the same value, for every row.

`window-without-order` reports row_number, ntile, lag, lead, first_value,
last_value, nth_value, rank, dense_rank, percent_rank, or cume_dist whose
OVER window has no ORDER BY. `row_number()` and `ntile()` over a window
with neither PARTITION BY nor ORDER BY are left to the opt-in
[unordered-row-numbering](unordered-row-numbering-rule-admission-2026-12-06.md)
rule, because numbering a whole result in arrival order is often intended.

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
resolved and not reported; PostgreSQL rejects both. A `row_number()` or
`ntile()` call whose resolved window has neither PARTITION BY nor ORDER BY is
skipped here and reported by unordered-row-numbering.

Positional functions are reported with `<name>() has a window without ORDER
BY, so it assigns values in arbitrary row order`; ranking functions with
`... so every row is a peer and gets the same value`. Aggregates used as
window functions, such as `sum(x) OVER ()`, and calls without OVER are not
reported.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports every positional and ranking function other than `row_number()`
and `ntile()` over an empty window, `row_number()` and `ntile()` over a
PARTITION BY window, directly and through a named window, a named
window, a parenthesized reference, and a named window that builds on another
window without ORDER BY. Its near misses are windows with ORDER BY directly,
through a named window, through a chain of two references, and through a
copied window, bare `row_number()` and `ntile()` over empty windows, an
undefined window name, an
aggregate over an empty window, `count(*)`, a call without OVER, a cyclic
reference, and an unterminated literal.

## False-Positive Boundary

For the positional functions a report is an arbitrary result. A window that
holds a single row is benign, and so is numbering that is meant to be
arbitrary, such as `INSERT INTO staging_ids SELECT row_number() OVER (),
payload FROM staging`, which uses the number only to make rows unique. That
second use needs a window without PARTITION BY, because numbers restart in
each partition, so the bare `row_number()` and `ntile()` form is left to the
restriction rule unordered-row-numbering. Over a partitioned window, and for
lag, lead, first_value, last_value, and nth_value in any window, the value
depends on which row lands where, so a report is a defect. For the ranking functions a
report is a constant column, which is never what `rank()` is written for.
An ORDER BY that leaves ties is accepted, which is a false negative.

`last_value(x) OVER (PARTITION BY a ORDER BY b)` uses the default frame,
which ends at the current row, so it returns the current row's last peer
rather than the partition's last row, and `nth_value` returns NULL until the
frame reaches the nth row. Since 2026-12-06 the rule reports that too; see
the default-frame section below.

## Preset

The rule joins the opt-in `suspicious` preset with the suspicious category,
as the ticket's determinism candidates propose. Adding it to the default
preset would change adoption under the
[compatibility policy](../../docs/compatibility-policy.md).

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: the order to number by is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, test files included.
Outside tests the query source helper finds 1,807 constant SQL texts there, 172
of them sqlc query constants. It reported nothing: no positional or ranking
window function in these texts runs over an unordered window. The rule is
preventive. go-passkey's and go-identity/oauth's test packages did not
type-check in the local checkouts and were not analyzed.

Each call costs a walk along its window references, at most the number of
named windows of its level.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.

## Default Frame, 2026-12-06

DEVELOP-6710 extends the rule to a second defect in the same functions.
Over a window with ORDER BY and no frame clause, the default frame is
`RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW`, so `last_value()`
returns the current row's last peer instead of the partition's last row,
and `nth_value(x, n)` is NULL until the nth row. The PostgreSQL
documentation of window functions says these functions consider only the
rows in the frame, which by default runs from the start of the partition
through the current row's last peer, that this "is likely to give
unhelpful results for last_value and sometimes also nth_value", and that a
frame specification on the OVER clause redefines it.

Contract: `last_value()`, and `nth_value()` unless its position is the
number 1, possibly parenthesized, zero-padded or cast as in `01`, `(1)` or
`1::int`, which the default frame always holds; a parameter such as `$1`
is reported, over a window that has
ORDER BY, directly or through the named windows it builds on, and no
`ROWS`, `RANGE` or `GROUPS` frame clause in any of them. The SQL scanner
now records a frame clause on each window. A frame that still ends at the
current row, such as `ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW`,
is taken as intended. When the call's window refers to a named window,
the help suggests the frame at the call site, `OVER (w ROWS BETWEEN
UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING)`, so a named window other
calls share stays as it is.

Fixture positives: `last_value` over a partitioned, ordered window,
`nth_value(x, 2)` over a named ordered window, and `last_value` over a
window that copies an ordered named window, `nth_value(x, $1)`, and an
uppercase `LAST_VALUE`. Near misses: an explicit unbounded frame,
`ROWS UNBOUNDED PRECEDING`, `nth_value` at `1`, `01`, `(1)`, `1::int` and
`( 1 )::bigint`, `first_value` and `lag` over an ordered
window, a frame in the named window, a frame added to a copied named
window, and a frame that ends at the current row on purpose.

A read-only run on 2026-12-06 over every module in the private application
monorepo and golib, 268 modules including Glippy, finds no reports, so the
extension is preventive. It stays in the rule's `suspicious` preset: a
report always returns rows the query did not mean, and a frame that ends at
the current row by design is written out.
