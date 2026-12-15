# Always-True Filter Rule Admission, 2026-12-05

## Defect

A WHERE clause that is always true keeps every row while looking scoped.
`DELETE FROM orders WHERE tenant_id = $1 OR 1 = 1` deletes every tenant's
orders, and `SELECT ... WHERE owner_id = $1 OR true` returns every owner's
rows to the caller. PostgreSQL evaluates the condition per row and keeps the
rows where it yields true
([WHERE clause](https://www.postgresql.org/docs/current/queries-table-expressions.html#QUERIES-WHERE)),
so an OR with a constant true branch keeps all of them. Such branches come
from debugging leftovers, a placeholder that was never replaced, or a filter
whose real condition was edited away.

`always-true-filter` reports a constant SQL WHERE clause whose top-level
condition is always true.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not evaluate WHERE conditions. SQL injection
scanners look for `OR 1=1` in user input, not in constant query text.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns and skips
scripts the scanner marks incomplete. For every SELECT, UPDATE, and DELETE
level, including subqueries and common table expressions, it removes
parentheses around the whole WHERE condition and splits it on top-level OR.

A condition is always true when it is:

- `TRUE` or `NOT FALSE`;
- a comparison of two numeric literals that holds, such as `1 = 1`, `2 > 1`,
  or `1.0 = 1`, with `=`, `<>`, `!=`, `<`, `<=`, `>`, or `>=`;
- an equality or inequality of two plain string literals that holds,
  such as `'a' = 'a'` or `'a' <> 'b'`, or of two boolean literals, such as
  `TRUE = TRUE`. Two strings that differ only in letter case are evaluated
  neither way: `'A' = 'a'` is false under PostgreSQL's default collation but
  true under the case-insensitive collations of MySQL and SQL Server, so
  neither `'A' = 'a'` nor `'A' <> 'a'` is reported;
- an OR with an always-true branch, or an AND whose parts are all always
  true, at any parenthesis nesting.

DELETE and UPDATE are reported whenever the WHERE clause is always true. A
SELECT is reported only when the always-true branch is ORed with other
conditions, because `WHERE true` alone on a SELECT is harmless. The message
names the branch and its effect, such as `the WHERE clause of this DELETE is
always true because of 1 = 1, so it deletes every row of orders`.

These are not reported:

- `WHERE 1 = 1 AND condition`, the dynamic query builder prefix, on any
  statement kind, because the other condition still filters; the ticket
  allowed accepting it only for SELECT, but it is not wrong anywhere;
- a column compared with itself, such as `x = x`, which is false for NULL
  and so filters NULL rows;
- comparisons involving parameters, casts, function calls, prefixed strings,
  or string ordering, which depends on collation;
- `WHERE CURRENT OF` and the WHERE of `ON CONFLICT ... DO UPDATE`;
- the AND inside `BETWEEN x AND y`, which is not a conjunction, and AND
  or OR inside a CASE expression, which belong to its conditions.

## Near Misses

The fixture in `internal/rulecatalog/always_true_filter_test.go` reports
`WHERE true`, `1 = 1`, an OR with a parameterized condition on a SELECT,
parenthesized OR groups, `NOT FALSE`, ANDs of true comparisons, boolean and
string equalities, string inequality, decimal and integer equality, every
numeric operator, and a SELECT inside an IN subquery. Its near misses are
`WHERE true` and `WHERE 1 = 1 AND ...` on a SELECT, `1 = 1 AND ...` on a
DELETE, `x = x`, false comparisons, string ordering, BETWEEN, WHERE CURRENT
OF, parameter self-comparison, hexadecimal literals, an ON CONFLICT WHERE,
non-wrapping parentheses, empty and trailing-OR conditions, mixed literal
kinds, prefixed strings, an incomplete literal, nested ORs without a true
branch, `'A' = 'a'` and `'A' <> 'a'`, and AND or OR inside CASE, including
`CASE WHEN a OR true OR b THEN c END`.

## False-Positive Boundary

A report is a filter that keeps every row. On DELETE and UPDATE that changes
the whole table, which
[unscoped-delete-update](unscoped-delete-update-rule-admission-2026-12-05.md)
would report if the clause were absent. On SELECT the OR branch defeats every
other condition in the WHERE clause. Neither is correct code, so no
noise-only form exists to narrow; a false positive would need the
evaluation of literals to be wrong.

## Preset

The ticket proposes `suspicious`. The rule joins the opt-in `suspicious`
preset with the suspicious category; adding it to the default preset would
change adoption under the [compatibility policy](../../docs/compatibility-policy.md).

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions. Unlike
unscoped-delete-update it also checks test files, since an always-true
filter is not a deliberate reset.

## Fix

No fix is offered. Removing the branch is right only when the branch is a
leftover; a placeholder may need the intended condition instead.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, including the 172 sqlc
constants, test files included. It reported nothing: none of the 1,807 constant
SQL texts outside tests, or the test texts, has an always-true WHERE clause.
Dynamic builders in these trees append conditions at run time, which the rule
does not read. The rule is preventive.

Each WHERE clause costs a linear pass per nesting level of its condition.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
