# SELECT * By Position Rule Admission, 2026-12-05

## Defect

`Scan` assigns result columns to its arguments by position, in database/sql
("the number of values in dest must be the same as the number of columns in
Rows", [Rows.Scan](https://pkg.go.dev/database/sql#Rows.Scan)) and in pgx,
whose `RowToStructByPos` maps columns to struct fields in order
([pgx](https://pkg.go.dev/github.com/jackc/pgx/v5#RowToStructByPos)).
`SELECT *` returns the table's columns in their current order, which a
migration changes. Adding a column makes the scan fail with a column-count
error at run time; dropping one column and adding another of the same type,
or recreating a table in a different order, silently swaps values between
fields. pgx's `RowToStructByName` maps by column name and is the fix the
ticket names.

`select-star-by-position` reports constant SQL whose outermost SELECT list or
RETURNING list contains `*` or `t.*` when its result is read by position in
the same function.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, and gocritic do
not read SQL. sqlc avoids the defect for its own queries by expanding `*` into
the column list at generation time, so regenerating after a migration
updates both the query and the scan.

## Contract

The rule visits calls whose query argument is a constant SQL text, as
[querySources](sql-scanner-2026-12-05.md#query-sources) recognizes them:
pgx v5 and database/sql query methods and wrappers with their method shape.
For a text that contains `*`, it looks at how the result is read:

- `conn.QueryRow(...).Scan(...)`, a chained Scan on the returned row;
- the variable the call assigns, as in `rows, err := conn.Query(...)` or
  `var rows, err = ...`, when the enclosing function calls `Scan` on it,
  including a wrapper's own row type with a Scan method, passes it to
  `pgx.ForEachRow`, or passes it to `pgx.CollectRows`, `CollectOneRow`,
  `CollectExactlyOneRow`, or `AppendRows` with `RowToStructByPos`,
  `RowToAddrOfStructByPos`, `RowTo`, or `RowToAddrOf`, with or without
  explicit type arguments. Only reads after the assignment and before the
  next assignment to the same variable count, so a variable reused for a
  second query does not join the two queries. When the variable is assigned
  more than once, a read also counts only inside the block, case clause, or
  select clause that holds the assignment, so a query assigned in one branch
  is not joined to a read after that branch. A read the assignment reaches
  only through a loop back edge, or through a closure defined earlier, is
  not followed.

It then reports the first `*` or `name.*` item of the outermost query's
SELECT or RETURNING lists, unwrapping a parenthesized shell with
`Query.Operand`, at the query argument. The message names the list, the
item, and the positional reader.

These are not reported:

- results mapped by name, such as `pgx.RowToStructByName`, or by a custom
  function;
- results returned from the function, stored in a field, or passed to
  another function;
- `*` inside a call such as `count(*)`;
- a bare `*` when every FROM item is a common table expression, a derived
  table, or a function call such as `unnest` or `generate_series`, whose
  columns the query itself fixes, and `t.*` or `(t).*` when `t` names such
  an item. FROM items split at commas and JOIN at the FROM clause's own
  token depth, so commas inside brackets such as `ARRAY[a, b]` do not split.
  The items of a parenthesized join are read one by one, items after `ROWS
  FROM (...)` are still read, and a CTE name matches only an unqualified
  table name, so `public.users` is a table even beside a CTE named users;
- non-constant SQL and incomplete scripts;
- sqlc query constants, which never contain `*`, and call sites inside
  generated files.

## Near Misses

The fixture in `internal/rulecatalog/select_star_by_position_test.go`
reports chained Scan, a qualified `u.*` read in a rows loop, a named constant
collected with `RowToStructByPos`, `RowToAddrOfStructByPos`, `RowTo` through
a `var` declaration, `AppendRows` with explicit type arguments and
`RowToAddrOf`, `ForEachRow`, `RETURNING *`, a parenthesized shell, a wrapper's
row type, a query inside a function literal, a second query assigned to a
reused rows variable, `u.*` over a table joined to a CTE, `*` over a table
joined to a LATERAL subquery, a parenthesized join, `u.*` inside a
parenthesized join, `ONLY`, a table listed after a function call or after
`ROWS FROM (...)`, a schema-qualified table that shares a CTE's name, and
`(u).*`. Its near misses are an
explicit column list, `RowToStructByName`, a custom row function, rows
passed to another function or not read, `count(*)`, `*` over a CTE, a
derived table, `unnest`, `generate_series` with a column alias list and
`ROWS FROM ... WITH ORDINALITY`, `t.*` over a LATERAL function, a joined
CTE, and a quoted derived alias, a CTE inside a parenthesized shell, a
reused rows variable whose first query is not read by position, a query
assigned in a branch that returns its rows while a loop after the branch
scans the first query, a parenthesized join of CTEs, a bracketed ARRAY with
a comma in a join condition, `(s).*` over a derived table, a non-constant table name, an unterminated literal, a result
used without Scan or discarded, two-value assignments and declarations, a
field assignment, a package-level row, a result returned from the function,
Exec, and an sqlc file whose constant is expanded and whose generated call
site uses `*`.

## False-Positive Boundary

A report is a query whose scan targets depend on the table's current column
order. It is wrong even when the targets match today, because the next
migration breaks it without a compile error. A false positive would need the
column set to be fixed by something the rule cannot see, such as a view whose
definition is frozen; listing the columns costs nothing and removes the
dependence. A function call in FROM is treated as having a fixed column set,
so a set-returning function declared to return a table's row type, as in
`RETURNS SETOF users`, is not reported; that misses a real case but never
reports a fixed one.

## Preset

The defect is a latent data-corruption bug, but adding a rule to the default
`correctness` preset changes adoption under the
[compatibility policy](../../docs/compatibility-policy.md), so the rule joins the
opt-in `suspicious` preset with the suspicious category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods, constants, and pgx functions,
and syntax to follow the result within the enclosing function. It skips
generated files, because sqlc expands `*`, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered. Listing the columns needs the schema, and switching to a
name-based mapper changes the struct's tags.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, test files included. It
reported nothing. Every constant query outside tests that contains `*` as a
select item uses it inside a common table expression, a LATERAL subquery, or the
source of an INSERT, with an explicit outer column list: go-sequencer's claim
query, go-organization's directory role and domain proof queries, and
application A's parcel and method reordering statements. The `*` queries in test
files are run with Exec, passed to plan logging, or used as tracer fixture text,
and none is read by position. sqlc's own queries in applications B, C, D, E and
F use `SELECT *` in their `.sql` files, which sqlc expands, so they are safe as
the rule assumes. The rule is preventive.

The rule computes the enclosing path only for calls whose constant query
text contains `*`, and then walks the enclosing function body once.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
