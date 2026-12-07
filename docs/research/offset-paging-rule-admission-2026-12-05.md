# OFFSET Paging Rule Admission, 2026-12-05

## Defect

`LIMIT n OFFSET m` makes PostgreSQL compute and discard the first m rows
before returning the page: "the rows skipped by an OFFSET clause still have
to be computed inside the server; therefore a large OFFSET might be
inefficient"
([LIMIT and OFFSET](https://www.postgresql.org/docs/current/queries-limit.html)).
Deep pages cost as much as reading everything before them, and rows inserted
or deleted between two requests shift the window, so a client sees a row
twice or never. Keyset paging, `WHERE (created_at, id) > ($1, $2) ORDER BY
created_at, id LIMIT $3`, reads only the page and is stable under writes.

`offset-paging` reports a statement-level OFFSET in constant SQL.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, and gocritic do
not read SQL, and sqlc's built-in checks do not flag OFFSET.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, including
sqlc constants, and skips incomplete scripts. It reports the OFFSET clause of
a statement's outermost query, or of any parenthesized shell between it and
the query the shells wrap, as in `((SELECT ...) OFFSET 5) LIMIT 10`, unless its value is `0`, `0 ROW`, or `0 ROWS`. OFFSET in a subquery or
common table expression is not reported, since it does not page a result the
client walks. The message quotes the OFFSET value; the help describes keyset
paging, and for an sqlc constant names the query and `.sql` file.

## Near Misses

The fixture in `internal/rulecatalog/offset_paging_test.go` reports a
parameter OFFSET, an OFFSET after a parenthesized query, OFFSET with FETCH,
and an sqlc constant. Its near misses are the three spellings of OFFSET 0,
OFFSET in an IN subquery and in a common table expression, a LIMIT without
OFFSET, and an unterminated literal.

## False-Positive Boundary

OFFSET is correct SQL. It is the wrong choice for large or changing tables
and for client-walked pages, and the right one for small fixed tables, admin
screens, and jumping to page n. The rule cannot tell which, so by the
phase-two convention for correct but context-dependent advice it is admitted
to the opt-in `restriction` preset, which a project enables where keyset
paging is its policy, rather than rejected.

The rule reports the cost of skipping rows, not their order. An OFFSET
without ORDER BY, which returns rows in no defined order, is a different
defect that `unordered-paging` reports, so one query can get both findings.

## Preset

`restriction`, enabled individually; it is not part of any curated profile.
The category is performance.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants. It runs on
generated files to read sqlc constants and reads no call site inside a
generated file. It supports Go 1.25 and later and honors ordinary
suppressions.

## Fix

No fix is offered. Keyset paging changes the API contract: callers pass the
last row's key instead of a page number.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, including the 172 sqlc
query constants, test files included. It reported nothing: no constant query in
these trees pages with a statement-level OFFSET. The rule documents the policy
for projects that opt in.

Each query source costs one scan of its text.

## Compatibility

This is a new rule in the opt-in restriction preset and does not change the
default preset, any curated profile, or any existing rule, so it is a minor
change.
