# DISTINCT ON Without ORDER BY Rule Admission, 2026-12-05

## Defect

`SELECT DISTINCT ON (expressions)` keeps the first row of each group of rows
that agree on the expressions. PostgreSQL documents that "the first row of
each set is unpredictable unless ORDER BY is used to ensure that the desired
row appears first", and that the ORDER BY must start with the DISTINCT ON
expressions
([SELECT, DISTINCT clause](https://www.postgresql.org/docs/current/sql-select.html#SQL-DISTINCT)).
Without ORDER BY, or with an ORDER BY that lists only the DISTINCT ON
expressions, the kept row is whichever the plan reads first: the "latest
order per customer" becomes any order per customer, and the choice changes
with plans, parallel scans, vacuum, and data growth.

`distinct-on-without-order-by` reports a DISTINCT ON whose query level has no
ORDER BY, or whose ORDER BY has no term after the DISTINCT ON expressions.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not inspect DISTINCT ON. PostgreSQL rejects an
ORDER BY whose leading terms differ from the DISTINCT ON expressions, but it
accepts both shapes this rule reports.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, skips
scripts the scanner marks incomplete, and walks every query level. A level
whose SELECT has a non-empty DISTINCT ON list is reported when the ORDER BY
that orders its rows, its own or that of the parenthesized shell it is the
operand of, is missing or has no more items than the DISTINCT ON list.

The messages are `DISTINCT ON without ORDER BY keeps an arbitrary row of each
group` and `ORDER BY has no term after the DISTINCT ON expressions, so each
group keeps an arbitrary row`. For an sqlc constant the help names the sqlc
query and `.sql` file.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports an sqlc constant without ORDER BY, an ORDER BY equal to the
DISTINCT ON expressions, DISTINCT ON in a FROM subquery whose ORDER BY
belongs to the outer level, and a parenthesized DISTINCT ON with LIMIT
outside. Its near misses are ORDER BY with a further term, a parenthesized
operand that orders itself, plain DISTINCT, a level without DISTINCT,
`DISTINCT ON ()`, an unterminated literal, and DISTINCT ON in an IN subquery
with a full ORDER BY.

## False-Positive Boundary

A report keeps an unspecified row per group. The only correct use of the
reported shapes is when each group has exactly one row, in which case
DISTINCT ON is not needed; the rule cannot see that, and the fix of adding a
unique tiebreaker costs nothing. Extra ORDER BY terms are trusted to pick the
row, so an extra term that ties within a group is a false negative.

## Preset

The ticket's determinism candidates are likely defects, so the rule joins the
opt-in `suspicious` preset with the suspicious category. Adding it to the
default preset would change adoption under the
[compatibility policy](../compatibility-policy.md).

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: which row each group keeps is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in `~/Developer/mono/apps`
and the 138 `~/Developer/golib` go-* modules, test files included. Outside
tests the query source helper finds 1,807 constant SQL texts there, 172 of
them sqlc query constants.
It reported nothing: no DISTINCT ON in these texts lacks a tiebreaking
ORDER BY. The rule is preventive. go-passkey's and go-identity/oauth's test
packages did not type-check in the local checkouts and were not analyzed.

Each query level costs one look at its SELECT and ORDER BY clauses.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
