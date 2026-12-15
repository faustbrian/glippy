# Unordered Paging Rule Admission, 2026-12-06

## Defect

OFFSET skips the first rows of a result. Without ORDER BY, PostgreSQL
returns rows "in an unspecified order" ([Sorting
Rows](https://www.postgresql.org/docs/current/queries-order.html)), and
its paging documentation warns that the planner takes LIMIT and OFFSET
into account, so "using different LIMIT/OFFSET values to select
different subsets of a query result will give inconsistent results
unless you enforce a predictable result ordering with ORDER BY" ([LIMIT
and
OFFSET](https://www.postgresql.org/docs/current/queries-limit.html)). A
pager that sends `SELECT id, name FROM users LIMIT $1 OFFSET $2` draws
each page from a different ordering, so the same row can appear on two
pages and another row on none. Nothing fails: the pages just look
plausible, and the drift grows with parallel scans, synchronized
sequential scans, updates that move rows, and data growth.

`unordered-paging` reports a SELECT with an OFFSET other than 0 and no
ORDER BY.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not look at OFFSET. `offset-paging`, in the
restriction preset, reports every OFFSET, ordered or not, and advises
keyset paging. The two rules report different defects: offset-paging the
cost of reading and discarding every skipped row, which grows with the
page number, and this rule pages whose rows PostgreSQL chooses in no
defined order, which is wrong whichever paging style a project chooses.
A query can get both findings. LIMIT or FETCH without OFFSET belongs to
the restriction rule
[unordered-limit](unordered-limit-rule-admission-2026-12-06.md), and a
non-unique ORDER BY to
[paging-order-without-tiebreaker](paging-order-without-tiebreaker-rule-admission-2026-12-06.md).

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns: pgx v5
and database/sql query methods, wrappers with the same method shape, and
sqlc-generated query constants. It skips scripts the scanner marks
incomplete.

It groups each SELECT level with the parenthesized shells it wraps, as
in `((SELECT id FROM t) OFFSET 5) LIMIT 10`, because the trailing
clauses of a shell apply to the query inside it. The group starts at a
level that is not the operand of a shell: a statement, a common table
expression, a subquery, an INSERT source, or a parenthesized branch of a
set operation. The group pages when one of its levels has an OFFSET
other than `0` or `NULL`, with or without `ROW` or `ROWS`, and it is
ordered when one of its levels has ORDER BY. A paging group without
ORDER BY is reported, except when the rows it skips cannot change the
result:

- an EXISTS operand, whose result depends only on whether a row remains;
- a FROM subquery whose rows the parent only counts: the parent's FROM
  is that subquery alone, its SELECT items are all `count(*)`, and it
  has no WHERE, GROUP BY, HAVING, or set operation;
- FOR ... SKIP LOCKED on any level of the group, a queue claim that
  takes any unlocked rows on purpose. PostgreSQL merges a shell's ORDER
  BY, LIMIT, OFFSET, and locking clauses into the SELECT inside it, so a
  lock on the shell and an OFFSET inside, or the reverse, are one claim.
  SKIP LOCKED in a nested subquery does not exempt the outer group;
- a SELECT whose FROM is one parenthesized subquery with its own ORDER
  BY, optionally aliased, as in `SELECT id FROM (SELECT id FROM t ORDER
  BY id) s OFFSET 10`, the pattern unordered-aggregate also accepts,
  when the outer level has no set operation, GROUP BY, DISTINCT,
  aggregate, or window call, any of which may reorder the rows.
  PostgreSQL does not promise that the order survives the outer level,
  but its [aggregate
  documentation](https://www.postgresql.org/docs/current/functions-aggregate.html)
  says rows from a sorted subquery "will usually work", and the rule
  stays silent where the author has stated an order;
- a SELECT whose items are all single literals, such as `SELECT 1 AS
  found`, since every row is the same;
- a SELECT without FROM, or whose items are each one aggregate call
  without OVER and with no GROUP BY, such as `SELECT count(*) AS n`,
  since it returns one row.

An output name, `AS name` or a bare name after an expression, is ignored
when the rule reads a SELECT item. The last two exemptions do not apply
to a level with UNION, INTERSECT, or EXCEPT, whose branches can differ.

Several paged levels in one query text, such as the subqueries of one
sqlc constant, share one position, and the rule reports that position
once, for the first of them.

The message is `OFFSET without ORDER BY skips rows of an arbitrary
order, so pages can repeat or miss rows`. For an sqlc constant, the help
names the query and its `.sql` file.

## Near Misses

The fixture in `internal/rulecatalog/sql_paging_determinism_test.go`
reports an sqlc constant with `LIMIT $1 OFFSET $2`, OFFSET on a
statement, on a shell, on a nested shell, after UNION ALL, on a
parenthesized UNION branch, in a common table expression, together with
FETCH, inside an IN subquery, on a grouped count, and in two subqueries
of one query, reported once. It also reports SKIP LOCKED only in a
nested subquery, an ordered FROM subquery under UNION, DISTINCT, GROUP
BY, a window, an aggregate, or a join, `OFFSET 0 + 1`, a counted
subquery that is filtered, joined, counted by column, or projected with
no items, a parameter and an IS NULL test as items. Its near misses are
ORDER BY on the level, inside the shell, and on the shell, OFFSET 0, `0
ROWS`, and NULL, LIMIT alone, an EXISTS operand, literal and aliased
literal SELECTs, aggregate and aliased aggregate SELECTs, a SELECT
without FROM, SKIP LOCKED on the same level and on the shell, an ordered
FROM subquery read plainly or through a scalar call, a subquery only
counted with `count(*) AS n`, an incomplete script, and a DELETE.

## False-Positive Boundary

An OFFSET without ORDER BY is a defect whenever the query can return
more rows than the OFFSET skips, since PostgreSQL then picks which rows
to skip. The rule is silent on the result shapes where no choice exists.
The one reported shape that can be correct is a filter that matches at
most one row, such as `WHERE id = $1 OFFSET 1`; an OFFSET there skips
everything and is a bug of its own. The rule does not rely on ORDER BY
being unique: that is the restriction rule
paging-order-without-tiebreaker.

## Preset

Every report is a query whose result PostgreSQL leaves unspecified while
the code reads it as a page of a stable sequence, so the rule joins the
`suspicious` preset with the suspicious category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: the order to page by is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 92 `~/Developer/golib` go-* module roots, test files included,
with only the three paging rules enabled. go-passkey's test package did not
type-check in the local checkout and was not analyzed.

unordered-paging reported nothing.

Each statement costs one walk over its query levels and their clauses.

## Compatibility

This is a new rule in the suspicious preset and does not change the
default preset.
