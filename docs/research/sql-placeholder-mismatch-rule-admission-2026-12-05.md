# `sql-placeholder-mismatch` Rule Admission, 2026-12-05

## Decision

Admit `sql-placeholder-mismatch` to the default `correctness` preset at
warning severity. The types-tier rule reads constant query text passed
to `Exec`, `Query`, `QueryRow` and their `Context` variants and to
`Batch.Queue`, and reports when the highest `$n` placeholder differs
from the number of arguments bound, when a `pgx.NamedArgs` literal has
no key for one of the query's `@name` placeholders, or when a
`pgx.StrictNamedArgs` literal's keys differ from them. Positional counts
are checked on pgx v5 and v4, pgxpool and `database/sql`; named
arguments are also checked on wrapper methods with the same `(…,
string, ...any)` signature. Generated files and ill-typed packages are
excluded, and no fix is offered.

## Defect And Sources

PostgreSQL binds exactly one value to each `$n`. pgx v5 compares the
argument count with the prepared statement's parameters and returns
"expected N arguments, got M" on every call, and in the simple protocol
its sanitizer fails on a missing or unused argument, so the code path
never works. pgx's `database/sql` driver and lib/pq report the same
mismatch. pgx's `NamedArgs` rewriter (`named_args.go`) looks up each
`@name` in the map with an exact, case-sensitive key and binds a missing
key as `NULL` without an error, while it ignores keys the query does not
use. A misspelled or differently cased key therefore writes or compares
`NULL` silently, which is the worse failure. `StrictNamedArgs` turns
both mismatches into errors on every call.

## Contract

The query is the SQL argument that `queryArgument` (in
`internal/rules/query_source.go`) recognizes, provided it directly
precedes the method's final variadic parameter, so `Prepare` is
excluded. Its text must be a constant, and it is read with the shared
`internal/sqlscan` tokenizer, so placeholders inside `--` and `/* */`
comments, string constants, quoted identifiers and dollar-quoted bodies
are ignored; text the scanner reports as incomplete is skipped. pgx
accepts the name of a prepared statement in place of SQL, so a pgx or
wrapper call whose text is one bare word is skipped. A statement name
that is not one bare word, such as `users.get`, scans as SQL and is
still reported.

Arguments are counted as pgx counts them. pgx consumes leading options
per method: `QueryExecMode` and query rewriters for `Exec`, those plus
`QueryResultFormats` and `QueryResultFormatsByOID` for `Query` and
`QueryRow`, and rewriters only for `Batch.Queue`; pgx v4's
`QuerySimpleProtocol` is an option for `Exec`, `Query` and `QueryRow`.
Any other leading argument, including a result-format value passed to
`Exec`, is bound and counted. A wrapper gets the widest option set. A
`NamedArgs` or `StrictNamedArgs` among the options switches the check
to names, because pgx then binds the rewriter's values instead of the
arguments. A leading argument of interface type, or another type with a
`RewriteQuery` method, makes the call unreadable and it is skipped.

Names follow pgx's lexer in `named_args.go`: any `@` outside string constants,
quoted identifiers and comments that is followed by an ASCII letter or
underscore starts a name of ASCII letters, digits and underscores, even directly
after an operator as in `id=@id` or `a<@b`. Names are compared case-sensitively,
as pgx looks keys up exactly. A named call is skipped when any key is not a
constant, the map is not a literal, the query also uses `$n`, or a dollar-quoted
body contains `@`, because pgx before v5.13 (the private application monorepo
pins v5.10 and v5.11) rewrites names inside dollar quotes. `database/sql` calls
are counted as written but skipped when an argument is `sql.NamedArg` or a pgx
type. Calls that spread an argument slice with `...` or pass a non-constant
query are skipped. Outside pgx-declared methods, a query with arguments but no
`$n` is not reported, because `database/sql` drivers for other databases use
`?`.

A query that declares parameters itself, `PREPARE`, `CREATE FUNCTION`
or `PROCEDURE`, or `EXPLAIN (GENERIC_PLAN)`, is not reported when no
argument is passed: pgx then sends it over the simple protocol and the
server reads the `$n` itself. Only the first statement's keyword is
read, so such a statement after another one is still reported.

## Fixture

`internal/rulecatalog/sql_arguments_test.go` uses stub pgx v5 and v4
modules and a wrapper package that does not import pgx. Positives cover
too few arguments through a named constant, arguments without
placeholders on pgx, `database/sql` with a reversed placeholder order,
`Batch.Queue`, a `NamedArgs` literal missing a key, a `StrictNamedArgs`
literal with an extra key, a `NamedArgs` key that differs only in case,
a name written directly after `=`, too many arguments after a
`QueryExecMode` option, a `QueryResultFormats` value bound by `Exec`, a
`QueryExecMode` value bound by `Batch.Queue`, a `NamedArgs` mismatch
through a wrapper, and a pgx v4 call. Near misses cover matching
counts, a reused `$1`, no placeholders and no arguments, spread
arguments, `QueryExecMode` given as a selector, a variable and a call,
`QueryResultFormats` on `QueryRow`, placeholders hidden in comments,
strings, quoted identifiers and dollar quotes, `@>`, `id=@id` and
`a<@b` with matching `StrictNamedArgs`, an extra `NamedArgs` key, named
arguments in a variable or with a non-constant key, `NamedArgs` mixed
with `$n`, an `@` inside a dollar-quoted body, a custom query rewriter,
an `any`-typed leading argument, prepared-statement names on `QueryRow`
and `Batch.Queue`, `PREPARE` and `EXPLAIN (GENERIC_PLAN)` without
arguments, positional mismatches through wrappers, `?` placeholders on
`database/sql` and on a wrapper, `sql.Named` and pgx types on
`database/sql`, unterminated text, an out-of-range parameter number,
`Prepare`, `fmt.Printf`, a non-constant query, and lookalike methods
with other signatures.

## False-Positive Boundary

The rule compares only the highest index with the count, as pgx does. A
query that skips an index, such as one using only `$2` with two
arguments, matches the count but fails at the server when it cannot
infer the unused parameter's type; that is a false negative. A query
whose text is assembled at run time is not read.

Three questions were settled during review:

- **Wrappers that add arguments.** A wrapper may bind its own value,
  such as a tenant ID as `$1`, before forwarding, so its positional
  count proves nothing. Positional counts are therefore checked only on
  pgx, pgxpool and `database/sql` methods. Named arguments are still
  checked through wrappers, because the keys and the query's names are
  both visible at the call and a wrapper that adds a positional value
  before the rewriter breaks the call anyway.
- **`$n` on `database/sql`.** `database/sql` checks the driver's parameter count
  for every driver, so a mismatch fails whatever the database. SQLite also
  accepts `$n`, but treats each as a name and counts distinct names, so a SQLite
  query that skips a number, such as `$1` and `$3` with two arguments, runs and
  is reported. Neither the private application monorepo nor golib uses SQLite,
  and the gap already fails on PostgreSQL, so the rule keeps reading `$n` on
  `database/sql` as PostgreSQL.
- **Connections that default to the simple protocol.** This affects
  only `sql-multi-statement-arguments`; the simple protocol still fails
  on a placeholder count mismatch.

## Hit Run

A read-only run covered all 10 modules under the private application monorepo at
`ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules on 2026-12-06.
`go-passkey` did not load because its tests still use `go-authentication/v2`;
every other module loaded. The run reported no findings. These mismatches fail
on every call, so code that has run once is already correct; the rule's value is
catching them before that first run, including in paths tests do not reach.

## Preset

`correctness`. Every report is a query that fails on each call or binds
`NULL` silently.

## Compatibility

A new rule in the default `correctness` preset; it adds findings for
projects using the default presets, so it ships in a minor release,
never a patch.

## Cost

One `sqlscan` pass over each constant query argument of a recognized
call. No CFG or SSA.
