# PostgreSQL Query Scanner and Query Sources, 2026-12-05

## Decision

Glippy reads SQL through a small in-house PostgreSQL scanner,
`internal/sqlscan`, and finds the SQL to read through one shared helper in
`internal/rules`, `querySources`. No rule reads either yet, so no finding
changes. The SQL content rules of DEVELOP-6629 (unscoped DELETE and UPDATE,
always-true filters, unordered paging, ordering determinism, and SELECT * by
position) build on them.

The helper reads two kinds of query source: a compile-time constant SQL
argument at a recognized pgx v5 or database/sql call, and the query constants
that sqlc writes into its generated Go files. Glippy does not lint `.sql`
files directly.

## Parser Choice

Glippy depends on four modules: go-toml, x/mod, x/sys, and x/tools. The
candidates for reading SQL were:

- **pg_query_go**, which wraps the real PostgreSQL parser through libpg_query.
  It needs cgo, which breaks glippy's static, cross-compiled release builds,
  and adds several megabytes of C to every binary. Its WebAssembly variant
  avoids cgo but adds a runtime and a larger binary.
- **A pure-Go PostgreSQL grammar**, such as the CockroachDB-derived parsers.
  These are full yacc grammars with large dependency trees, they follow
  another dialect's grammar, and they reject input they cannot parse, which
  includes newer PostgreSQL syntax.
- **A scanner** that tokenizes exactly and recovers only the structure the
  rules need. It has no dependency beyond the standard library's `strings`,
  accepts every input, and can say where its view of a query is uncertain.

The rules need statement kinds, clause positions, ORDER BY terms, and
function calls, not a full syntax tree or name resolution, so glippy uses a
scanner. A rule that needs certainty skips a script whose `Incomplete` field
reports an unterminated constant or comment, unbalanced parentheses or
brackets, a CASE without END at a query level's own depth, or nesting past
the scanner's limit.

## What the Scanner Recognizes

`Tokenize` follows PostgreSQL's lexical rules: `--` and nested `/* */`
comments; `'...'` constants with `''` escapes; `E'...'` with backslash
escapes; `B'...'`, `X'...'`, `N'...'`, and `U&'...'` constants; `"quoted
identifiers"` with `""` escapes and `U&"..."`; `$tag$...$tag$` and `$$...$$`
dollar quoting; `$n` parameters and pgx and sqlc `@name` parameters;
numbers with fractions, exponents, `0x`, `0o`, `0b` prefixes, and
underscores; `::` casts; and operators, including the rule that a
multi-character operator ends in `+` or `-` only when it also contains one of
`~ ! @ # % ^ & | ` ?`. Keywords match case-insensitively. Every byte outside
a token is whitespace.

`Scan` splits statements on semicolons outside parentheses and records each
token's parenthesis and bracket depth. Each statement becomes a tree of query
levels: the statement itself, each `WITH` common table expression (including
`RECURSIVE`, column lists, `[NOT] MATERIALIZED`, and `SEARCH` or `CYCLE`
clauses), each parenthesized subquery, and the unparenthesized query of
`INSERT ... SELECT`. A parenthesized set operation, such as
`((SELECT a FROM t) UNION (SELECT a FROM u) LIMIT 10)`, is one level whose
operands are its children. A parenthesis counts as a query only when its
contents start with SELECT, VALUES, or WITH, or are a parenthesized query
followed by a set operation, ORDER BY, LIMIT, OFFSET, FETCH, a FOR locking
clause, or the closing parenthesis, so `((SELECT 1) + 1)` is an expression
around one subquery. The parentheses of a call's argument list never form a
level, so in `json_agg((SELECT ...) ORDER BY t.id)` the ORDER BY belongs to
the aggregate and `row_to_json((SELECT ...))` has one subquery level.
`Query.Operand` unwraps a parenthesized shell such as
`(SELECT a FROM t ORDER BY a) LIMIT 10` to the one query its trailing
clauses apply to. A level records its kind (SELECT, INSERT, UPDATE,
DELETE, MERGE, VALUES, or another statement), and for a subquery the
parenthesis whose preceding token says how it is used, such as `EXISTS`,
`IN`, `ANY`, or `=`.

Each level lists its own clauses with their keyword and body ranges: WITH,
SELECT (with ALL, DISTINCT, and the DISTINCT ON expressions), INTO, FROM,
WHERE (with WHERE CURRENT OF), GROUP BY, HAVING, WINDOW, UNION, INTERSECT
and EXCEPT, ORDER BY, LIMIT, OFFSET, FETCH, locking clauses (strength,
NOWAIT, and SKIP LOCKED), VALUES, INSERT INTO, ON CONFLICT, UPDATE, SET,
DELETE FROM, USING, MERGE INTO, WHEN, and RETURNING. SELECT, GROUP BY, ORDER
BY, SET, VALUES, and RETURNING also carry their comma-separated items.
Clause keywords count only at the level's own depth and outside CASE
expressions, so `ORDER BY` inside `array_agg(...)` or `OVER (...)`, `FROM`
inside `extract(... FROM ...)`, and `WHERE` inside an
`ON CONFLICT ... DO UPDATE` start no clause. `FROM` after `IS [NOT]
DISTINCT` compares two values in every level kind, so it starts no clause
in a SELECT, UPDATE SET, or WHERE; a column or alias named `distinct`
before `FROM` still ends the SELECT list.

A writing level records its target table, possibly schema-qualified, which
`Script.TargetName` returns with quoted identifiers resolved, and an INSERT
records its column list. An ON CONFLICT clause records its conflict target
columns or `ON CONSTRAINT` name and whether it does NOTHING or UPDATE.

Each level also lists its function calls: the normalized name, argument
ranges, DISTINCT, a `*` argument, `ORDER BY` items inside the call, `WITHIN
GROUP (ORDER BY ...)`, `FILTER (WHERE ...)`, and the `OVER` window with its
referenced window name, `PARTITION BY` items, and `ORDER BY` items. Named
windows from a WINDOW clause are listed per level. A word before `(` is not
a call when it is a keyword such as `IN`, `EXISTS`, `ANY`, `ARRAY`, `VALUES`,
or `JOIN`, a type modifier after `::` or `AS`, or an `INSERT INTO` target.

Helpers return a range's text, the parts of a column reference such as
`t.id` for tie-breaker checks, and an ORDER BY item's expression without
`ASC`, `DESC`, `USING`, and `NULLS` modifiers.

## Query Sources

`querySources` serves a rule that declares `NodeCallExpr` and `NodeFile` and
runs on generated files. For a call outside a generated file, it returns the
SQL argument when go/types reports it as a constant string: a literal, a
named constant (local, package-level, or imported), a constant concatenation,
or a constant of a string alias. A non-constant argument, such as a
`fmt.Sprintf` result, returns nothing.

The recognized calls reuse query-in-loop's receiver resolution, which moved
into the shared `resolveMethodCall` helper without changing query-in-loop's
method table or findings:

- pgx v5 `Conn`, `Tx`, and pgxpool `Pool`, `Conn`, and `Tx`: `Exec`, `Query`,
  and `QueryRow` (SQL is the second argument) and `Prepare` (third);
- pgx v5 `Batch.Queue` (first);
- database/sql `DB`, `Tx`, and `Conn`: `Exec`, `Query`, `QueryRow`, and
  `Prepare` (first) and their `Context` variants (second).

database/sql `Stmt` and pgx prepared-statement execution take no SQL text,
so they supply none; their SQL is the `Prepare` call's.

## Wrapper Sources

Most code in these trees does not call pgx directly. The private application
monorepo's repositories declare their own interfaces that copy pgx's methods so
tests can fake them, and golib's postgres packages pass concrete work types
whose `Exec` and `Query` methods run the statement in the caller's transaction.
The helper therefore also recognizes a method of any interface or concrete type,
named or not, whose signature has the shape of a pgx or database/sql query
method:

- `Exec`, `Query`, or `QueryRow` taking `(context.Context, string, ...any)`,
  with the SQL second, as pgx does;
- `Exec`, `Query`, or `QueryRow` taking `(string, ...any)`, with the SQL
  first, as database/sql does;
- `ExecContext`, `QueryContext`, or `QueryRowContext` taking
  `(context.Context, string, ...any)`, with the SQL second.

The SQL parameter may have any type whose underlying type is `string`, the
variadic element must be the empty interface, and the results do not matter,
since wrappers return their own row and count types. Methods promoted
through embedding count. The exact names and parameters keep unrelated
methods out: a method that takes no variadic `...any`, takes `...string`,
lacks the context parameter, or has another name, such as `Run` or a
`Query(ctx, audit.Query)` lookup, is not a source. A wrapper is named by its
declaring type, such as `postgres.Work.Exec`, or by the bare method name for
an unnamed interface.

Methods declared in Cassandra's gocql drivers
(`github.com/gocql/gocql` and `github.com/apache/cassandra-gocql-driver/v2`)
have the same shape, but their CQL scans as SELECT and would misfire rules
about PostgreSQL semantics, so they are not sources. A variadic parameter
whose element is a type parameter is not `...any` either, even when the type
parameter is constrained by `any`.

A wrapper's own body, which forwards its `sql` parameter to pgx, is not a
constant and supplies nothing, so a query is never counted twice.
query-in-loop keeps its own method table and does not recognize wrappers, so
its findings do not change.

## sqlc

Applications A, B, C, D and E in the monorepo use sqlc. sqlc generates a `DBTX`
interface and calls the queries through it, so call-site recognition does not
see them. Two options were considered: (a) read the query constants sqlc writes
into its generated Go files, or (b) lint the `.sql` files that `sqlc.yaml` or
`sqlc.json` names.

Glippy reads the generated constants (option a):

- Glippy's discovery, cache, suppression, and reporting pipeline handles Go
  files only. Option b would need a second file kind through every stage.
- The generated constant is the text the database receives. sqlc rewrites
  `sqlc.arg` and `@name` into `$n`, expands `*` into the column list, and
  drops the trailing semicolon, so the `.sql` text is not what runs. Inline
  `--` comments inside a query body survive into the constant, so an opt-out
  comment written in the query reaches the rule. A comment above the
  `-- name:` line becomes a Go doc comment and does not.
- The mapping back is exact. sqlc writes a `// source: <file>.sql` header
  line and starts every constant with `-- name: <Query> :<kind>`.
  `querySource.Origin` renders them as `sqlc query FindThing in search.sql`
  so a finding names the query and file to edit, and a rule's help should say
  to fix the `.sql` query and regenerate.

A file counts as sqlc output when it carries the standard generated-code
header and its header comments include `// Code generated by sqlc.`. Its
query constants are the top-level string constants whose value starts with
`-- name:`. Call sites inside generated files are skipped, so other
generators' code is never reported. Glippy refuses to write generated files,
so rules offer no fix on sqlc constants.

## Measured Corpus

The helper and scanner ran read-only over the ten Go modules in the private
application monorepo and the 138 `~/Developer/golib` go-* modules through a
throwaway census rule that was not committed. Counts exclude `_test.go` files
unless stated.

| Source | monorepo | golib | total |
| --- | --- | --- | --- |
| Constant SQL at a pgx or database/sql call | 394 | 392 | 786 |
| Constant SQL at a wrapper call | 237 | 612 | 849 |
| sqlc query constants | 172 | 0 | 172 |
| Non-constant SQL at a recognized or wrapper call | 112 | 360 | 472 |

Without wrapper recognition, the helper finds 958 constant queries: 82% at call
sites and 18% sqlc constants, or 70% and 30% in the monorepo alone. With it, the
helper finds 1,807: 43% at pgx and database/sql calls, 47% at wrappers, and 10%
sqlc constants. Test files add 669 pgx and database/sql calls and 42 wrapper
calls in the monorepo, and 60 and 46 in golib. The sqlc constants are in
application B (65), D (81), C (13), E (10), and A (3).

In the monorepo, 227 of the 237 wrapper calls go through repository-local
interfaces and 10 through concrete types; in golib, 568 of the 612 go through
concrete work types and 44 through interfaces. Outside tests, one constant SQL
argument to a method with a query method's name remains unrecognized:
go-passkey's `w.Query(bounded, p, sql, ...)` takes an extra parameter before the
SQL. Every wrapper text outside tests is a SELECT, INSERT, UPDATE, DELETE, or
`SET` statement; the few non-SQL strings, such as `page` and `boundary`, are
labels passed to fakes in monorepo test files and scan as statements of another
kind, which the content rules ignore.

Across all 2,607 constant texts found, including tests and wrapper calls, the
scanner reported no incomplete script, and every one of the 4,187 query
levels it built had the leading clause its kind requires, or a set
operation. It recorded 2,687 function calls. 2,546 texts are single
statements of SELECT, INSERT, UPDATE, or DELETE; the rest are SET, CREATE,
ALTER, TRUNCATE, LOCK, transaction control, test-database commands, and a
few multi-statement texts.

## Binary Size and Build Time

The package links only `strings`. Nothing in the binary imports it until the
first rule does, so this change adds 160 bytes to the `-trimpath` darwin
arm64 binary (26,776,466 to 26,776,626 bytes). A build with the census rule
linked was 122,608 bytes (0.46%) larger than the base, an upper bound for
the scanner and helper together. Recompiling `internal/sqlscan` alone takes
about 0.1 seconds.

## Limits

- The scanner is not a validator. Malformed SQL yields a best-effort
  structure; `Incomplete` covers unterminated tokens, unbalanced
  delimiters, a CASE without END, and nesting past the limit below.
- `U&"..."` identifiers decode `\XXXX`, `\+XXXXXX`, and `\\` escapes, but a
  `UESCAPE` clause that changes the escape character is not applied.
- Query levels nest at most 1,000 deep, so hostile input cannot exhaust the
  stack. The level at the limit is recorded empty and the script is marked
  incomplete.
- Statements other than SELECT, INSERT, UPDATE, DELETE, MERGE, and VALUES,
  such as `CREATE VIEW ... AS SELECT` or `EXPLAIN`, are not broken into
  clauses and record no calls. Their parenthesized subqueries are still
  scanned.
- `TABLE name` is not treated as a SELECT.
- Semicolons inside `BEGIN ATOMIC ... END` function bodies split statements.
- A table alias with a column list but no `AS`, such as `FROM f() t(a)`,
  reads as a call of `t`.
- Only constant SQL is read. Queries built at run time, and constants passed
  through wrappers the helper does not recognize, are not.
- psql meta-commands and variables such as `:name` are not PostgreSQL syntax
  and are not recognized.

## Testing

`internal/sqlscan` has table tests for every token kind and every clause,
call, and window form above, including malformed input, and is at 100%
statement coverage. `FuzzScan` checks that every input scans without
panicking, that tokens cover all non-whitespace bytes in order, and that
every statement, query, clause, item, call, and window range lies inside its
owner; it ran 15.6 million inputs locally and is listed in the fuzz
workflow. The helper's tests type-check fixtures against stub pgx and
database/sql packages and cover each recognized method, constant forms,
unrecognized receivers, sqlc files with and without a source line, other
generators, and hand-written files.
