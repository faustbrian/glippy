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
`sql-value-interpolation`: `database/sql`, pgx v5, pgxpool, and pgx
`Batch.Queue`, followed through `+`, `fmt.Sprintf`, and local variables. It
reports every non-constant string operand in any position, identifiers
included, and a query that is entirely a parameter, a field, or a helper's
result. Numeric operands and verbs, `strconv` results, pgx
`Identifier.Sanitize`, and `pq.QuoteLiteral` and `pq.QuoteIdentifier`
results are not reported, nor are constant SQL and test files. Each has a
fixture.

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
repository wrappers and interfaces shaped like them, it reports 793. They
are classified from the operand text at each location:

| Kind | Count | Classification |
| --- | ---: | --- |
| Schema name chosen when the store is built, such as `s.schema + ".table"` | 374 | identifier, checked at construction |
| Whole query from a parameter, field, or helper function, such as a wrapper passing `sql` on | 293 | statement assembled elsewhere |
| Statement fragments from helpers such as `subjectSelect(r.schema)`, and other spliced text | 82 | identifiers and prebuilt SQL |
| Table or column name, or a column list from a helper | 43 | identifier |
| Lock list `strings.Join(tables, ", ")` | 1 | identifiers |

The `go-migrations` ledger name, already a `sql-value-interpolation`
finding, is among the spliced text. The largest users are `go-identity`
(425), `go-oauth-server` (121), Track (38), Location (29),
`go-state-machine`, `go-workflow`, and `go-migrations`, which all keep the
schema configurable or pass prebuilt statements through a wrapper. None is
an injection, which is why the rule is opt-in.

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
