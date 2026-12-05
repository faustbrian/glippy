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
golib modules, nested modules included, reported 255 findings, 32 of them
in the applications. They are classified from the operand text at each
location; two operands that start on another line are counted with the
whole-query group:

| Kind | Count | Classification |
| --- | ---: | --- |
| Schema name chosen when the store is built, such as `s.schema + ".table"` | 132 | identifier, checked at construction |
| Whole query from a parameter, field, or helper function | 107 | statement assembled elsewhere |
| Table or column name from an allowlist | 11 | identifier |
| Placeholder lists such as `VALUES ($1, $2), ...` | 3 | generated placeholders, values stay parameters |
| `go-migrations` ledger name compared as a value | 1 | already a `sql-value-interpolation` finding; not exploitable |
| Lock list `strings.Join(names, ",")` | 1 | identifiers |

The largest users are `go-identity` (risk, oauth, session, and others),
`go-oauth-server`, and `go-migrations`, which all keep the schema
configurable. The applications' findings are Track, Postal, Location,
Checkout, Forex, and Rate repositories that select tables or pass prepared
statement text. None is an injection, which is why the rule is opt-in.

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
