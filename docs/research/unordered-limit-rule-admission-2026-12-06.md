# Unordered Limit Rule Admission, 2026-12-06

## Defect

LIMIT and FETCH keep the first rows of a result. PostgreSQL documents
that "when using LIMIT, it is important to use an ORDER BY clause that
constrains the result rows into a unique order. Otherwise you will get
an unpredictable subset of the query's rows" ([LIMIT and
OFFSET](https://www.postgresql.org/docs/current/queries-limit.html)).
The common shape is a subquery that picks "the" row, `UPDATE orders SET
address_id = (SELECT id FROM addresses WHERE user_id = $1 LIMIT 1) WHERE
id = $2`, which takes whichever address the plan reaches first once a
user has two. A capped list, `SELECT id FROM events WHERE ... LIMIT
100`, returns a different hundred rows between runs.

`unordered-limit` reports a SELECT with LIMIT or FETCH, no OFFSET, and
no ORDER BY.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md), and go vet, staticcheck, gocritic,
and sqlc do not check LIMIT. OFFSET without ORDER BY is reported by the
suspicious rule
[unordered-paging](unordered-paging-rule-admission-2026-12-06.md), so
this rule skips a group with an OFFSET and reports each query once.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns and
skips incomplete scripts. It groups each SELECT level with its
parenthesized shells exactly as unordered-paging does, at every level:
statements, common table expressions, subqueries, INSERT sources, and
parenthesized branches of set operations.

A group limits its rows when one of its levels has LIMIT other than
`ALL`, `NULL`, or `0`, or has FETCH. It is reported when it limits, has
no OFFSET other than 0, and has no ORDER BY on any of its levels, with
the same exemptions as unordered-paging: an EXISTS operand, a subquery
its parent only counts with `count(*)`, FOR ... SKIP LOCKED on any level
of the shell chain, a SELECT that reads one subquery with its own ORDER
BY and does nothing that reorders it, a SELECT of literals only, and a
SELECT that returns one row because it has no FROM or only aggregates
without GROUP BY. Output names on SELECT items are ignored, so `SELECT 1
AS found` and `SELECT count(*) AS n` are exempt. Like unordered-paging,
it reports one query position once.

A limit of one row, `LIMIT 1`, `FETCH FIRST ROW ONLY`, or `FETCH FIRST 1
ROWS ONLY`, gets the message `LIMIT of one row without ORDER BY picks an
arbitrary row when more than one matches` (with FETCH for FETCH). Any
other limit gets `LIMIT without ORDER BY returns an arbitrary subset of
the rows`.

## Near Misses

The fixture in `internal/rulecatalog/sql_paging_determinism_test.go`
reports an sqlc `:one` query with LIMIT 1, a capped list, a value
subquery in SET, FETCH with a count, FETCH FIRST ROW, FETCH NEXT 1 ROW,
a batch subquery in IN, a unique-key lookup, FOR UPDATE without SKIP
LOCKED, a grouped count, a windowed count, a mixed literal list, a UNION
of literals, an empty SELECT list, and an aliased column. Its near
misses are ORDER BY on the level, inside the shell, and on the shell, an
ordered FROM subquery, LIMIT ALL, LIMIT NULL, LIMIT 0, LIMIT with
OFFSET, an EXISTS operand, literal and aliased literal SELECTs,
aggregate and aliased aggregate SELECTs, a SELECT without FROM, SKIP
LOCKED on the same level, on a value subquery, and on the shell, a
subquery only counted, and a set operation without a limit.

## False-Positive Boundary

Many limits are meant to take any matching rows, and the rule reports
them too:

- a lookup on a unique key, `WHERE email = $1 LIMIT 1`, which matches at
  most one row, because the rule cannot see which columns are unique;
- a batch that drains work in any order, such as `DELETE FROM t WHERE id
  IN (SELECT id FROM t WHERE expired LIMIT 1000)`;
- a cap that guards memory, where any subset is acceptable.

Those reports are correct code, so the rule is not admissible to
`suspicious`.

## Preset

The rule joins the opt-in `restriction` preset with the suspicious
category, for teams that want every limited result to have a stated
order. No narrower default form is sound: a one-row limit in a value
subquery is the defect the ticket describes, but the same shape after a
unique-key filter is correct and indistinguishable without the schema.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: which rows to keep is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 92 `~/Developer/golib` go-* module roots, test files included,
with only the three paging rules enabled. go-passkey's test package did not
type-check in the local checkout and was not analyzed.

unordered-limit reported 27 query positions, all in the monorepo: 22 in
application A, five of them in integration tests, two sqlc constants in
application B, two in application C, and one in application D. The reviewed
reports are correct code of the shapes the false-positive boundary names. Count
guards such as `LIMIT 2` or `LIMIT $2` with `len(ids)+1`, in application A's
identity capture and publication readers, read every row and fail on extra ones.
One-row lookups on a store id, a carrier type code, or an operation's identity
filter on columns the code treats as unique. No report was confirmed as a
defect, which is why the rule is opt-in.

Each statement costs one walk over its query levels and their clauses.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change
the default preset.
