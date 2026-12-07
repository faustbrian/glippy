# SQL Value Interpolation Rule Admission, 2026-12-05

## Defect

A string spliced into SQL text with `+` or `fmt.Sprintf` becomes part of
the statement. A value that contains a quote ends the SQL literal and adds
SQL of its own: SQL injection. Query parameters (`$1` for pgx, `?` or `$1`
for `database/sql`) keep values out of the statement text. gosec reports
string-built queries as G201 (`Sprintf`) and G202 (concatenation). Part of
DEVELOP-6609.

## Existing Coverage

No Glippy rule reports it. `query-in-loop` recognizes the same database
methods but checks loop placement only.

## Why Not gosec's Contract

gosec reports any query built from a non-constant operand. In our code that is
almost always an identifier: a schema name validated when a store is
constructed, a table chosen from an allowlist, or a column list. Parameters
cannot replace identifiers, so those reports have no fix. A text search of the
non-test code in the monorepo applications and golib found 373 query calls whose
SQL is built with `fmt.Sprintf` or `+`, and every one the hit run below did not
report splices an identifier, for example `go-state-machine`'s `fmt.Sprintf("...
FROM %s.state_machine_instances ...", store.schema)`, application A's legacy
migration choosing among nine tables, and `go-identity`'s per-schema statements.

## Contract

The rule reports a non-constant string or byte slice operand spliced into a
query only where the statement expects a value:

- inside an unterminated string or dollar-quoted constant; or
- right after `=`, `<>`, `!=`, `<`, `>`, `<=`, `>=`, `LIKE`, `ILIKE`,
  `IN (`, `VALUES (`, `LIMIT`, or `OFFSET`.

Both are decided from the tokens of `internal/sqlscan`, the shared
PostgreSQL scanner, so an apostrophe inside a comment, a quoted
identifier, an `E''` escape string, or a dollar-quoted constant does not
change the state, and a splice inside a comment or a quoted identifier is
not a value position. The first version counted `'` characters, so a
comment such as `-- the customer's orders` flipped the quote state.

The query is the SQL argument of a call that `querySources` recognizes,
the same receiver resolution the other SQL rules use: `Query`,
`QueryContext`, `QueryRow`, `QueryRowContext`, `Exec`, `ExecContext`,
`Prepare`, and `PrepareContext` on `database/sql` `DB`, `Tx`, and `Conn`;
`Query`, `QueryRow`, `Exec`, and `Prepare` on pgx v5 `Conn` and `Tx` and
pgxpool `Pool`, `Conn`, and `Tx`; pgx `Batch.Queue`; and any interface or
concrete method shaped like those, such as a repository's
`Exec(ctx, sql string, args ...any)` or sqlc's `DBTX`. pgx comes first
because it is our standard; `database/sql` is covered the same way. The rule follows `+`, `fmt.Sprintf` with a constant
format, and a local variable built with `=`, `:=`, and `+=` before the call.
A query run inside a function literal, such as an `errgroup.Go` callback,
follows a variable it captures from an enclosing function through that
function's assignments before the literal. When the captured variable is
also assigned at or after the start of the literal, the literal may run
after that assignment, so the variable stays one operand and nothing in it
is reported: a miss rather than a report of text the query may not run.
The finding is on the spliced operand.

## Near Misses

Each has a fixture: identifiers after `FROM`, `SELECT`, and `.`, including
`%[1]s` schema formats; constants in value positions; `%d` and other numeric
verbs; operands that are not strings; `strconv` results; pgx
`Identifier.Sanitize`; a value already passed as `$1`; a splice after a
closed literal such as `'a' AS label,`; a splice after `ORDER BY`; a query
that is a function parameter; SQL built in a function that does not run it;
placeholder lists built with `strings.Repeat("?,", n)` or with
`strings.Join` of a local slice of `"$" + strconv.Itoa(i)` or
`fmt.Sprintf("$%d", i)` elements; and test files. A value built into one
variable and run by two queries is reported once, at the first query that
reports it, also when one of them runs in a function literal that captures
the variable, an operand one query reaches twice is reported once, and
an eleven-operand `+` chain keeps its quote state. The scanner review added
near misses for an apostrophe in a comment, a quoted identifier holding an
apostrophe, an escape string and a dollar-quoted constant before an
identifier splice, a splice inside a quoted identifier, and one inside a
block comment; and positives through an interface wrapper, a concrete
wrapper method, an interface field, an escape string, and an unterminated
dollar-quoted constant.

## False-Positive Boundary

A string identifier after `=`, as in `SET search_path = ` + schema, is
reported. DDL such as `CREATE ROLE ... PASSWORD '...'` cannot take
parameters; such a value needs a literal-quoting function, and
`pq.QuoteLiteral` and `pq.QuoteIdentifier` results are accepted. A value
spliced through `strings.Builder` or a helper function is not seen.

## Frequency And Classification

With the shared receiver resolution, the rule sees 853 query calls outside
tests whose SQL is not constant: 265 on pgx or `database/sql` types
directly and 588 through wrappers and interfaces. The first version saw
only the direct ones. By how the SQL is built, 418 are concatenations or
`fmt.Sprintf` calls, more than the 373 that the earlier text search
found, 307 are variables built earlier, and 128 are other expressions such
as helper calls. The earlier text search did not keep its list of sites,
so the recognized share of those 373 cannot be computed site by site; the
census above counts the same kind of site, query calls with built SQL
outside tests, directly from the recognized calls.

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported five findings before the
test exemption; after it, and with placeholder lists accepted, only the
`go-migrations` finding remains. The run with the scanner's quote state and
wrapper receivers reports the same single finding:

| Location | Classification |
| --- | --- |
| `go-migrations` `postgres/ledger_discovery.go`, `c.relname='` + `ledgerName(namespace)` + `'` | true positive by contract, not exploitable: the namespace passes identifier validation first; `$1` would be the cleaner form |
| Application A `<app>-legacy-migrate` integration test, two `CREATE ROLE ... PASSWORD '...'` | test DDL with hex passwords, which PostgreSQL does not accept as parameters |
| Application A `postgres` integration tests, two `ALTER TABLE ... CHECK (... '<ulid>')` | test DDL with generated IDs |

Test files are exempt for that reason. No exploitable injection was found,
so nothing is filed.

## Frequency, Cost, And Dogfood

The run covered Glippy itself, which is one of the golib modules, and
reported nothing there. Eight golib modules did not load because their
local dependencies are out of step, so they were not checked: `go-identity/apikey/postgres`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/oauth`, `go-identity/reference`,
`go-identity/risk/postgres`, `go-library-tools/release/compatibility-consumer`,
and `go-passkey`.

Cost probe: on application A, the largest application module, a warm run of
`glippy lint --only=sql-value-interpolation` took 1.2 to 1.6 seconds against 1.4 to 2.3
seconds for `--only=yoda-condition` over the same packages, so the rule's
cost is within run-to-run variation; package loading dominates. The rule builds fragments only for the query argument of a recognized database call, and follows each local variable through the assignments of one function.

## Compiler And Go Vet Boundary

The compiler and `go vet` treat SQL as an ordinary string: neither checks
what is spliced into a query, on any supported Go version, so there is no
overlap.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the receiver and operand types and for constant
text. It visits calls, skips test files, generated files, and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None automatic: moving a value to a parameter renumbers placeholders and
changes the argument list.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
