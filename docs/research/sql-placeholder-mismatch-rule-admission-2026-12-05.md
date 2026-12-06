# `sql-placeholder-mismatch` Rule Admission, 2026-12-05

## Decision

Admit `sql-placeholder-mismatch` to the default `correctness` preset at
warning severity. The types-tier rule reads constant query text passed
to `Exec`, `Query`, `QueryRow` and their `Context` variants and to
`Batch.Queue`, and reports when the highest `$n` placeholder differs
from the number of arguments bound, when a `pgx.NamedArgs` literal has
no key for one of the query's `@name` placeholders, or when a
`pgx.StrictNamedArgs` literal's keys differ from them. It covers pgx v5
and v4, pgxpool, `database/sql`, and any wrapper or interface method
with the same `(…, string, ...any)` signature, which is how mono's
applications reach the pool. Generated files and ill-typed packages are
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
are ignored; text the scanner reports as incomplete is skipped.

Arguments are counted as pgx counts them. For pgx and wrappers, leading
`QueryExecMode`, `QueryResultFormats`, `QueryResultFormatsByOID` and
pgx v4 `QuerySimpleProtocol` options are consumed first. A leading
`NamedArgs` or `StrictNamedArgs` switches the check to names, because
pgx then replaces every argument with the rewriter's values. A leading
argument of interface type, or another type with a `RewriteQuery`
method, makes the call unreadable and it is skipped. Names follow pgx's
lexer: an ASCII letter or underscore followed by ASCII letters, digits
and underscores, compared case-sensitively. A named call is skipped when
any key is not a constant, the map is not a literal, the query also
uses `$n`, or a dollar-quoted body contains `@`, because pgx's lexer
rewrites names there that the scanner skips. `database/sql` calls are
counted as written but skipped when an argument is `sql.NamedArg` or a
pgx type. Calls that spread an argument slice with `...` or pass a
non-constant query are skipped. Outside pgx-declared methods, a query
with arguments but no `$n` is not reported, because `database/sql`
drivers for other databases use `?`.

## Fixture

`internal/rulecatalog/sql_arguments_test.go` uses stub pgx v5 and v4
modules. Positives cover too few arguments through a named constant,
arguments without placeholders on pgx, `database/sql` with a reversed
placeholder order, an interface wrapper, `Batch.Queue`, a `NamedArgs`
literal missing a key, a `StrictNamedArgs` literal with an extra key, a
`NamedArgs` key that differs only in case, too many arguments after a
`QueryExecMode` option, and a pgx v4 call. Near misses cover matching
counts, a reused `$1`, no placeholders and no arguments, spread
arguments, `QueryExecMode` given as a selector, a variable and a call,
`QueryResultFormats`, placeholders hidden in comments, strings, quoted
identifiers and dollar quotes, `@>`, an extra `NamedArgs` key, named
arguments in a variable or with a non-constant key, `NamedArgs` mixed
with `$n`, an `@` inside a dollar-quoted body, a custom query rewriter,
an `any`-typed leading argument, `?` placeholders on `database/sql` and
on a wrapper, `sql.Named` and pgx types on `database/sql`, unterminated
text, an out-of-range parameter number, `Prepare`, `fmt.Printf`, a
non-constant query, and lookalike methods with other signatures.

## False-Positive Boundary

The rule compares only the highest index with the count, as pgx does. A
query that skips an index, such as one using only `$2` with two
arguments, matches the count but fails at the server when it cannot
infer the unused parameter's type; that is a false negative. A wrapper
that adds its own arguments before forwarding, such as a tenant ID bound
as `$1`, would be reported; the hit run found no such wrapper. A query
whose text is assembled at run time is not read.

## Hit Run

A read-only run covered all 10 modules under `~/Developer/mono/apps`
at `ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules on
2026-12-06. `go-passkey` did not load because its tests still use
`go-authentication/v2`; every other module loaded. The run reported no
findings. These mismatches fail on every call, so code that has run once
is already correct; the rule's value is catching them before that first
run, including in paths tests do not reach.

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
