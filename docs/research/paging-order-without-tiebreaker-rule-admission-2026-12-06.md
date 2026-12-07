# Paging Order Without Tiebreaker Rule Admission, 2026-12-06

## Defect

ORDER BY decides the order only between rows whose ORDER BY values
differ. PostgreSQL returns rows that tie "in an implementation-dependent
order" ([Sorting
Rows](https://www.postgresql.org/docs/current/queries-order.html)), and
its paging documentation asks for "an ORDER BY clause that constrains
the result rows into a unique order" ([LIMIT and
OFFSET](https://www.postgresql.org/docs/current/queries-limit.html)).
`SELECT id, title FROM posts ORDER BY created_at DESC LIMIT 50 OFFSET
50` splits rows that share a timestamp across the page boundary in
whatever order each plan produces, so a row can appear on both pages or
neither. Keyset paging has the same problem: `WHERE created_at < $1
ORDER BY created_at DESC LIMIT 50` skips the rest of a tie. The fix is a
unique last term, usually the primary key.

`paging-order-without-tiebreaker` reports a SELECT with ORDER BY and
LIMIT, OFFSET, or FETCH whose last ORDER BY term is not a configured key
column.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md), and go vet, staticcheck, gocritic,
and sqlc do not check ORDER BY. A paging query without any ORDER BY is
reported by
[unordered-paging](unordered-paging-rule-admission-2026-12-06.md) or
[unordered-limit](unordered-limit-rule-admission-2026-12-06.md);
DISTINCT ON without a deciding term by `distinct-on-without-order-by`.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, skips
incomplete scripts, and groups SELECT levels with their shells as
unordered-paging does. A group is checked when it has LIMIT, OFFSET, or
FETCH and an ORDER BY with at least one item.

The last ORDER BY item, without ASC, DESC, USING, and NULLS modifiers,
is the tiebreaker. A positional item such as `ORDER BY 2` is read as the
SELECT item it names when that item exists, without its output name, so
`SELECT p.id AS post_id ... ORDER BY 1` ends in `p.id`. The group is
reported unless the tiebreaker is a column reference, bare or qualified,
whose last part is in the `key-columns` option, by default `["id"]`.
Names compare as PostgreSQL folds them, so `"id"` and `ID` match `id`,
and configured names are written that way.

It is not reported when:

- the tiebreaker is a call of `random()`, which asks for an arbitrary
  order;
- the ORDER BY names every DISTINCT ON expression, which PostgreSQL
  requires it to start with and which is unique in the output, every
  GROUP BY item, read through positions, or every item of a SELECT
  DISTINCT without ON, so each output row has its own ORDER BY values;
- the limit is FETCH ... WITH TIES and there is no OFFSET, since
  PostgreSQL then returns every row that ties with the last one;
- the group is an EXISTS operand, a subquery its parent only counts, has
  FOR ... SKIP LOCKED on any level of its shell chain, or returns one
  row, with the exemptions of unordered-paging.

Like unordered-paging, it reports one query position once.

The message is `ORDER BY ends in <term>, which may not be unique, so
rows that tie can move between pages`.

## Near Misses

The fixture in `internal/rulecatalog/sql_paging_determinism_test.go`
reports an sqlc constant ordered by created_at, OFFSET and LIMIT paging
by a timestamp, a qualified non-key column, a positional term, a
positional term naming an aliased timestamp, a call, an out-of-range and
a non-integer position, a UNION, a GROUP BY the ORDER BY does not cover,
a SELECT DISTINCT it does not cover, an ordered shell operand, OFFSET
alone, FETCH ONLY, FETCH WITH TIES after OFFSET, and two subqueries of
one query, reported once. Its near misses end in `id`, `p.id`, `"id"
NULLS LAST`, a position naming `id` or an aliased `p.id`, and
`random()`; cover every DISTINCT ON expression, GROUP BY item, including
`GROUP BY 1`, or DISTINCT item, including an aliased one; use FETCH WITH
TIES without OFFSET; return one aggregate row; have no paging or no
ORDER BY; carry SKIP LOCKED on the same level or on the shell; or sit in
EXISTS. With `key-columns = ["uuid"]`, a uuid tiebreaker is accepted and
`id` is reported.

## False-Positive Boundary

The rule judges uniqueness by name, not by the schema. A unique column
other than `id`, such as a slug or an external reference, is reported
until it is added to `key-columns`; an output alias such as `ORDER BY
user_key` for `u.id AS user_key` is not resolved; and a composite key
whose last column is not a key column on its own is reported. In the
other direction, an `id` that is not unique in a join is trusted. Paging
by a timestamp that happens to be unique, such as one written under a
lock, is correct but reported.

## Preset

Reports include correct code whenever a non-`id` column is unique, so
the rule joins the opt-in `restriction` preset with the suspicious
category. The configuration option lets a project name its key columns.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions. A missing
`key-columns` option or an empty entry in it is a configuration error.

## Fix

No fix is offered: the unique column to add is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 92 `~/Developer/golib` go-* module roots, test files included,
with only the three paging rules enabled. go-passkey's test package did not
type-check in the local checkout and was not analyzed.

paging-order-without-tiebreaker reported 43 query positions: 35 in the private
application monorepo, nine of them sqlc constants in applications A and B and
one in an application C test, and eight in golib's go-queue-control-plane and
go-sequencer. The reviewed reports end in columns that are unique within the
query's filter: application A's `attempt_number` under `UNIQUE (operation_id,
attempt_number)`, a per-revision `sequence`, `public_id`, `idempotency_key`, and
`source_locator_digest`. They are correct code, which is why the rule is opt-in
and has key-columns; no report was confirmed as a defect.

Each statement costs one walk over its query levels, and each checked
group compares its ORDER BY with its GROUP BY or SELECT items once.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change
the default preset.
