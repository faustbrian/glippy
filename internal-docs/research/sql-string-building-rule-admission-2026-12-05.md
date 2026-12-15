# SQL String Building Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for SQL built from strings. gosec reports queries built
with `fmt.Sprintf` or concatenation from non-constant operands as G201 and
G202. The suspicious rule `sql-value-interpolation` (see its
[record](sql-value-interpolation-rule-admission-2026-12-05.md)) reports the
narrow case of a value spliced where a query parameter belongs. This record
admits gosec's broad contract as an opt-in rule, for a codebase that wants
constant SQL or a reviewed suppression for every dynamic part.

## Contract

`sql-string-building` uses the same queries and the same builder as
`sql-value-interpolation`: `database/sql`, pgx v5, pgxpool, pgx
`Batch.Queue`, and any interface or concrete method shaped like their query
methods, which `querySources` recognizes, followed through `+`,
`fmt.Sprintf`, and local variables. It reports every non-constant string
operand in any position, identifiers included, and a query that is entirely
a parameter, a field, or a helper's result, except when the whole query is
the SQL parameter of a method that is itself shaped like a query method and
never assigns that parameter or takes its address, whose callers are
checked instead. A wrapper that splices the parameter into other text, or
rewrites it with `strings.ReplaceAll`, `fmt.Sprintf`, or a prefix, is still
reported. Query calls inside a function literal are checked with that
literal, not with the enclosing function, so a query run both in a
goroutine and after it is still reported. Each operand is reported once per function, at the first
query that reaches it. Numeric operands and verbs, `strconv` results, pgx
`Identifier.Sanitize`, `pq.QuoteLiteral` and `pq.QuoteIdentifier` results,
placeholder lists built with `strings.Repeat` of a constant or
`strings.Join` of placeholder text, constant SQL, and test files are not
reported. Each has a fixture, as do an interface wrapper receiver, a query
variable run by two calls, and a whole query from a field.

## Why Restriction

Schema and table names cannot be query parameters. Code that chooses the
schema when a store is built, or keeps its statements in helper functions,
is correct, and the rule cannot see how those strings were checked.
Requiring constant SQL is a policy, so the rule is enabled only by exact ID.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported 255 findings with the
first version, which recognized only direct pgx and `database/sql` calls.
With the shared receiver resolution of `querySources`, which also covers
repository wrappers and interfaces shaped like them, it reports 685. Each
operand is reported once per function, and the SQL parameter inside a
method that is itself shaped like a query method is skipped, since its
callers are checked; without those two, the count was 793. The hits are
bucketed by the operand text at each location and are not audited for
injection beyond the `sql-value-interpolation` run over the same code:

| Kind | Count | Classification |
| --- | ---: | --- |
| Schema name chosen when the store is built, such as `s.schema + ".table"` | 362 | identifier, checked at construction |
| Whole query from a parameter, field, or helper function | 197 | statement assembled elsewhere |
| Statement fragments from helpers such as `subjectSelect(r.schema)`, and other spliced text | 82 | identifiers and prebuilt SQL |
| Table or column name, or a column list from a helper | 43 | identifier |
| Lock list `strings.Join(tables, ", ")` | 1 | identifiers |

The `go-migrations` ledger name, already a `sql-value-interpolation` finding, is
among the spliced text. The largest users are `go-identity` (368),
`go-oauth-server` (109), application A (28), application B (26),
`go-migrations`, `go-transactional-outbox`, `go-workflow`, and
`go-state-machine`, which keep the schema configurable or pass prebuilt
statements through a wrapper. The rule is opt-in because these are dynamic SQL
by design.

## Preset

`restriction`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the receiver and operand types and for constant
text. It visits calls, skips test files, generated files, and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Constant SQL needs a schema fixed at build time or a query per table.

## Compatibility

New opt-in rule; no profile or default-reachable preset includes it.
