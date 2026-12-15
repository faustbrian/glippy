# Unscoped DELETE And UPDATE Rule Admission, 2026-12-05

## Defect

A `DELETE` or `UPDATE` without a `WHERE` clause changes every row of its
table. PostgreSQL documents this directly: "If the WHERE clause is absent,
the effect is to delete all rows in the table"
([DELETE](https://www.postgresql.org/docs/current/sql-delete.html)), and an
UPDATE without WHERE updates all rows
([UPDATE](https://www.postgresql.org/docs/current/sql-update.html)). The
statement compiles, its parameters still bind, and tests that run against a
fresh table often still pass. One dropped condition in an edit, or a query
copied without its filter, turns a single-row write into a table-wide one.

`unscoped-delete-update` reports a constant DELETE or UPDATE statement whose
own query level has no WHERE clause.

## Existing Coverage

No glippy rule read query text before the scanner in
[the scanner record](sql-scanner-2026-12-05.md). go vet, staticcheck, and
gocritic do not read SQL. sqlc's `vet` runs only rules a project writes
itself, and migration linters such as squawk check DDL, not DML. MySQL's
`sql_safe_updates` mode rejects the same statements at run time, which is
the closest precedent; PostgreSQL has no equivalent setting.

## Contract

The rule reads every compile-time constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns: arguments of
pgx v5 and database/sql query methods, of wrapper methods with their names
and parameter shapes, and sqlc-generated query constants. It skips a script
the scanner marks incomplete.

For each statement it walks every query level, including data-modifying
common table expressions such as `WITH gone AS (DELETE FROM t RETURNING id)
SELECT ...`. A level of kind DELETE or UPDATE without a WHERE clause is
reported at the query argument, or at the sqlc constant, with a message
naming the statement kind and target table, such as `DELETE on
app.sessions has no WHERE clause, so it deletes every row`. For an sqlc
constant the help names the sqlc query and `.sql` file to fix.

These are not reported:

- `TRUNCATE`, which says the whole table is intended;
- `WHERE CURRENT OF cursor`, which is a WHERE clause;
- a statement whose SQL carries a comment containing
  `glippy:allow-unscoped` followed by a reason, such as
  `-- glippy:allow-unscoped nightly reset of the cache table`; the marker
  must end at the end of the comment, whitespace, or a colon, and the
  marker without a reason does not count. A comment belongs to the
  statement it is inside or precedes, and a comment on the same line as a
  semicolon, before the next statement starts, belongs to the statement
  that semicolon ends;
- MySQL forms that PostgreSQL rejects: LIMIT at the statement's own depth,
  a JOIN in the UPDATE or DELETE target, as in `UPDATE a JOIN b ON ... SET`,
  and `DELETE t FROM t JOIN u`. A PostgreSQL `UPDATE ... FROM a JOIN b`
  without WHERE is still reported, because it updates every target row;
- `INSERT ... ON CONFLICT DO UPDATE SET ...` and `MERGE ... THEN DELETE`,
  which act only on conflicting or matched rows;
- statements in `_test.go` files (see below);
- a WHERE clause that is always true, which
  [always-true-filter](always-true-filter-rule-admission-2026-12-05.md)
  reports.

## Near Misses

The fixture in `internal/rulecatalog/unscoped_delete_update_test.go` reports
DELETE and UPDATE through database/sql, pgx `Conn`, `Pool`, and `Batch`, a
concrete wrapper, a named constant, a quoted schema-qualified target in a
CTE, `UPDATE ... FROM` and `DELETE ... USING` without WHERE, the second
statement of a two-statement script, a marker without a reason, a statement
with no target, an sqlc constant, the statement before or after an opt-out
comment that belongs to its neighbor, a marker run into another word, and
an `UPDATE ... FROM a JOIN b`. Its near misses are a scoped DELETE,
WHERE CURRENT OF, TRUNCATE, line and block opt-out comments with reasons, a
non-constant table name, an unterminated literal, a SELECT, an INSERT with ON
CONFLICT DO UPDATE, a MERGE that deletes matched rows, an always-true WHERE,
an UPDATE whose SET uses IS DISTINCT FROM, a call site inside a non-sqlc
generated file, a whole-table DELETE in a test file, MySQL LIMIT and JOIN
forms, a colon-separated reason, and an sqlc constant whose opt-out comment
is inside the query body.

## False-Positive Boundary

A report is a statement that changes every row each time it runs. It is
wrong unless every row is intended, and then TRUNCATE or the opt-out comment
records that intent in the SQL itself, where the next editor sees it.

The first hit run reported 19 statements, all in `_test.go` files: application
A's migration and claim-store integration tests reset `tracking_events`,
`outbox_events`, `deliveries`, and migration bookkeeping tables, and go-lease's
integration test rewrites `lease_fences`, all on disposable test databases. Each
is intended. Test files are therefore excluded, the narrow default form of the
rule. A test that writes a shared database is the residual risk, and it is
listed as a known limitation.

## Preset

The ticket proposes `suspicious`. A report is a likely data-loss defect, but
adding a rule to the default `correctness` preset changes adoption under the
[compatibility policy](../../docs/compatibility-policy.md), so the rule joins the
opt-in `suspicious` preset with the suspicious category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants. It runs on
generated files so it can read sqlc constants, and reads no call site inside a
generated file. It supports Go 1.25 and later. Ordinary `//glippy:` suppressions
work in hand-written files. For sqlc output, where the Go file is regenerated,
the opt-out belongs in the query's `.sql` file at the end of a line of SQL, not
on a line of its own. sqlc v1.31.1 keeps a comment that follows SQL on the same
line in the constant, but its StripComments drops every whole-line `--` comment
anywhere in the query, and moves those that come right after the `-- name:` line
into the Go doc comment, as application B's `claim_renewal.sql` shows.

## Fix

No fix is offered. The missing condition is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, including 172 sqlc query
constants in the private application monorepo's applications A to E. Outside
tests the helper finds 1,807 constant SQL texts. With test files excluded the
rule reports nothing: every production DELETE and UPDATE in these trees has a
WHERE clause. The 19 test hits above were classified as intended and led to the
test-file exclusion. go-passkey's and go-identity/oauth's test packages did not
type-check in the local checkouts, so their test files were not analyzed; that
does not affect the result, since test files are excluded.

Each query source costs one scan of its text, which is linear in its length,
and one walk of its query levels.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
