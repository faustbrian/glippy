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
scripts the scanner marks incomplete, and walks every query level. Each
SELECT of a level with a non-empty DISTINCT ON list is reported when the
ORDER BY that orders its rows is missing or has no more items than the
DISTINCT ON list.

The ORDER BY that orders a level's rows is the first one found along its
shell chain: the level itself, the queries its parenthesized shells wrap, and
each shell that wraps it, as in `(SELECT DISTINCT ON (a) a, b FROM t) ORDER
BY a, b`. A parenthesized query right after a WITH clause, as in `WITH c AS
(...) (SELECT DISTINCT ON (a) a, b FROM c) ORDER BY a, b`, is a shell operand
too. PostgreSQL allows one ORDER BY in such a chain and applies it to
the innermost query. In a level with UNION, INTERSECT, or EXCEPT, the level's
ORDER BY sorts the combined rows, so every unparenthesized branch, the first
included, has no ORDER BY; a parenthesized branch is its own level and keeps
its own ORDER BY.

A SELECT whose items are all literals or written as DISTINCT ON
expressions, as in `SELECT DISTINCT ON (customer_id) customer_id FROM
orders` or `SELECT DISTINCT ON (a) 1 FROM t`, is not reported: every row of
a group projects the same values, so the kept row makes no difference. An
item's `AS` alias is ignored, and an integer DISTINCT ON expression stands
for the SELECT item at that position, as PostgreSQL resolves it, so
`SELECT DISTINCT ON (1) a FROM t` is not reported either. Items are compared
token by token, names by the identifier they stand for and other tokens by
their exact text.

The messages are `DISTINCT ON without ORDER BY keeps an arbitrary row of each
group` and `ORDER BY has no term after the DISTINCT ON expressions, so each
group keeps an arbitrary row`. For an sqlc constant the help names the sqlc
query and `.sql` file.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports an sqlc constant without ORDER BY, an ORDER BY equal to the
DISTINCT ON expressions, DISTINCT ON in a FROM subquery whose ORDER BY
belongs to the outer level, and a parenthesized DISTINCT ON with LIMIT
outside, a parenthesized DISTINCT ON whose outer ORDER BY repeats only the
DISTINCT ON expression, DISTINCT ON in the first and in a later
unparenthesized branch of a UNION ALL with an ORDER BY, and SELECT lists that
differ from the DISTINCT ON expressions by an operator, a name, or a
number, a
positional DISTINCT ON naming an item that leaves another item free, and a
WITH-clause operand whose outer ORDER BY repeats only the DISTINCT ON
expression. Its near misses are ORDER BY with a
further term, a parenthesized operand that orders itself, a parenthesized
operand ordered by its shell and by a shell two levels out, a parenthesized
UNION branch with its own ORDER BY, a WITH-clause operand ordered by its
shell, SELECT lists made only of the DISTINCT ON expressions, with
case-folded and quoted names, aliases, literals, and positional DISTINCT ON
expressions, plain DISTINCT, a level
without DISTINCT, `DISTINCT ON ()`, an unterminated literal, and DISTINCT ON
in an IN subquery with a full ORDER BY.

## False-Positive Boundary

A report keeps an unspecified row per group. The correct uses of the
reported shapes are a group that has exactly one row, in which case DISTINCT
ON is not needed, and a SELECT list whose items compute only from the
DISTINCT ON expressions without being written as them, such as `a + 0`; the
rule cannot see either, and the fix of adding a
unique tiebreaker costs nothing. Extra ORDER BY terms are trusted to pick the
row, so an extra term that ties within a group is a false negative.

## Preset

The ticket's determinism candidates are likely defects, so the rule joins the
opt-in `suspicious` preset with the suspicious category. Adding it to the
default preset would change adoption under the
[compatibility policy](../../docs/compatibility-policy.md).

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: which row each group keeps is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, test files included. A
second run after the shell, set-operation, and projection changes covered the
ten monorepo modules and the 92 golib go-* module roots, and also reported
nothing. Outside tests the query source helper finds 1,807 constant SQL texts
there, 172 of them sqlc query constants. It reported nothing: no DISTINCT ON in
these texts lacks a tiebreaking ORDER BY. The rule is preventive. go-passkey's
and go-identity/oauth's test packages did not type-check in the local checkouts
and were not analyzed.

Each query level costs one look at its SELECT and ORDER BY clauses.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
