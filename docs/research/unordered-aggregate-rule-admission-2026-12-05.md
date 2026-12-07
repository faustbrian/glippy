# Unordered Aggregate Rule Admission, 2026-12-05

## Defect

`array_agg`, `string_agg`, `json_agg`, `jsonb_agg`, `json_object_agg`,
`xmlagg`, and the SQL/JSON `json_arrayagg` and `json_objectagg` added in
PostgreSQL 16 build their result in the order their input rows arrive. PostgreSQL
documents that this order is unspecified unless the call has its own ORDER
BY, as in `array_agg(x ORDER BY y)`
([Aggregate Expressions](https://www.postgresql.org/docs/current/sql-expressions.html#SYNTAX-AGGREGATES),
[Aggregate Functions](https://www.postgresql.org/docs/current/functions-aggregate.html)).
The arrival order changes with plans, parallel workers, hash aggregation, and
data growth, so the same query returns differently ordered arrays, strings,
and JSON documents between runs. That breaks equality checks, content
hashes, caches, snapshot tests, and API output that clients diff.

`unordered-aggregate` reports a call of one of these aggregates with no ORDER
BY in its argument list, either without an OVER window or with a window that
has no ORDER BY.

## Existing Coverage

No glippy rule read query text before the
[scanner](sql-scanner-2026-12-05.md). go vet, staticcheck, gocritic, and
sqlc's built-in checks do not inspect aggregate calls.

## Contract

The rule reads every constant SQL text that
[querySources](sql-scanner-2026-12-05.md#query-sources) returns, skips
scripts the scanner marks incomplete, and walks every query level's calls,
matching the normalized function name with or without a schema qualifier. A
listed aggregate is reported, with `<name> without ORDER BY inside the call
builds its result in an arbitrary row order`, unless:

- it has ORDER BY inside the call;
- it has an OVER window with ORDER BY, directly or through the named
  windows it builds on, or a window name the level does not define. An
  aggregate over a window without ORDER BY, such as `array_agg(x) OVER
  (PARTITION BY a)`, takes its rows in an unspecified order and is reported
  with `<name> over a window without ORDER BY builds its result in an
  arbitrary row order`; the sorted-subquery idiom below does not apply to
  it, because a window without ORDER BY gives its frame no defined order
  even when the rows come from a sorted subquery;
- its query level's FROM clause is a single parenthesized subquery with
  ORDER BY, optionally aliased, as in
  `SELECT array_agg(x) FROM (SELECT x FROM t ORDER BY x) s`. PostgreSQL's
  documentation says that supplying the input from a sorted subquery
  "will usually work", so this long-standing idiom is not reported. A join or
  a column-alias list next to the subquery, where that guarantee is weaker,
  is still reported.

`jsonb_object_agg` is not listed: jsonb stores object keys in its own order,
so only duplicate keys depend on input order. `json_object_agg` keeps the
input order in its text and is listed. DISTINCT inside the call does not
define the output order, so `array_agg(DISTINCT x)` is reported.
`json_objectagg` accepts no ORDER BY in its SQL-standard syntax, so its help
points to a sorted subquery or to `json_object_agg(key, value ORDER BY key)`.
`json_objectagg(... RETURNING jsonb)` builds a jsonb object, whose key order
does not depend on the input, and is still reported.

## Near Misses

The fixture in `internal/rulecatalog/sql_ordering_determinism_test.go`
reports an sqlc constant, each listed aggregate, DISTINCT, a schema-qualified
call, an unordered FROM subquery, an ordered subquery joined to another
table, an ordered subquery with a column-alias list, an aggregate in a
scalar subquery, an aggregate without FROM, and a FROM whose only subquery
is in the WHERE clause, aggregates over a PARTITION BY window and over a
named empty window, and `json_arrayagg` and `json_objectagg` without
ordering. Its near misses are aggregates with ORDER BY, aggregates over an
ordered window, directly and through a named window, an aggregate over an
undefined window name, `json_arrayagg` with ORDER BY and `json_objectagg`
over an ordered subquery, `jsonb_object_agg`, `count`, `max`, ordered FROM
subqueries with and without an alias, a doubly parenthesized ordered
subquery, and an unterminated literal.

## False-Positive Boundary

A report is a result whose order is unspecified. That is a defect when the
caller compares, hashes, caches, or returns the result. It is not when the
caller treats the result as a set: an array used with `= ANY`, a JSON array
unmarshalled into a map, a list only measured or searched. The rule cannot
see the consumer.

The hit run below found nine reports, all of the second kind, so the rule
reports correct code in practice.

## Preset

The ticket calls unordered aggregates a determinism defect, and they are one
when the order reaches a comparison or a client. The hit run found only
set-like uses, which are correct code, so under the admission convention the
rule is admitted to the opt-in `restriction` preset, where a team that
returns aggregates to clients can enable it, rather than to `suspicious`. It
has the suspicious category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve query methods and constants, runs on
generated files to read sqlc constants without reading their call sites,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: the ORDER BY expression is program knowledge.

## Frequency, Cost, And Dogfood

The read-only hit run covered the ten Go modules in the private application
monorepo and the 138 `~/Developer/golib` go-* modules, test files included.
Outside tests the query source helper finds 1,807 constant SQL texts there, 172
of them sqlc query constants. It reported nine calls, all in an application's
integration tests, and none in golib or in production code. A second run after
the window and SQL/JSON additions covered the ten monorepo modules and the 92
golib go-* module roots and reported the same nine calls:

- `process_integration_test.go:734` builds a `jsonb_agg` diagnostic that is
  only logged;
- `hakonen_native_ingest_integration_test.go:193, 198, 203` and
  `native_webhook_publication_integration_test.go:284, 288` collect ids with
  `array_agg` and pass them to `= ANY` or compare them as sets;
- `tracking_account_capture_integration_test.go:433` aggregates revision
  history that the test only searches with `bytes.Contains`;
- `tracking_event_associated_feed_http_integration_test.go:222` checks a
  one-element `array_agg` result;
- `tracking_event_associated_feed_integration_test.go:348` aggregates
  identifiers into a fixture snapshot unmarshalled into a map.

Each is order-insensitive, so none is a defect. go-passkey's and
go-identity/oauth's test packages did not type-check in the local checkouts
and were not analyzed.

Each call costs a name lookup and, for a listed aggregate, one look at its
level's FROM clause.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
