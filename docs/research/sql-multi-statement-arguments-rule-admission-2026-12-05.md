# `sql-multi-statement-arguments` Rule Admission, 2026-12-05

## Decision

Admit `sql-multi-statement-arguments` to the default `correctness`
preset at warning severity. The types-tier rule reads constant query
text passed to `Exec`, `Query`, `QueryRow` and `Batch.Queue` on pgx v5
and v4 and pgxpool, and on wrapper methods with the same signature that
are declared in a package importing pgx, and reports when the text
contains more than one statement and at least one argument is bound. A
call that selects `pgx.QueryExecModeSimpleProtocol`, or pgx v4's
`QuerySimpleProtocol(true)`, is not reported. Generated files and
ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

A query with arguments goes through PostgreSQL's extended query
protocol, whose Parse message accepts exactly one statement. The server
rejects anything more with "cannot insert multiple commands into a
prepared statement", so the call fails every time. pgx v5 uses the
extended protocol for every exec mode except
`QueryExecModeSimpleProtocol`, which interpolates arguments client-side
and sends a simple query, and it switches to the simple protocol itself
only when no argument is left (`conn.go`, "Always use simple protocol
when there are no arguments"). pgx's `database/sql` driver and lib/pq
prepare queries with arguments the same way. The PostgreSQL protocol
documentation and pgx's `QueryExecMode` documentation describe both.

## Contract

Statements are the non-empty statements `internal/sqlscan` splits on
top-level semicolons outside comments, string constants, quoted
identifiers and dollar-quoted bodies, so a trailing semicolon and a
function body containing semicolons do not count; incomplete text and
prepared-statement names are skipped. Bound arguments and leading
options follow `sql-placeholder-mismatch`. pgx keeps reading options
after a query rewriter and the last exec mode wins, so a
`QueryExecModeSimpleProtocol` after `NamedArgs` selects the simple
protocol, and a `QueryExecModeExec` after it selects the extended one.
A `NamedArgs` or `StrictNamedArgs` value binds one argument per distinct
`@name`, so an empty rewrite leaves no argument and pgx uses the simple
protocol. A `QueryExecMode` held in a variable or returned by a call is
unknown and skips the call.

`database/sql` calls are not checked. The driver is chosen at run time, and
SQLite drivers run several statements with arguments one after another. A
wrapper is checked only when its declaring package imports pgx or pgxpool, which
is how the monorepo's applications reach the pool.

## Fixture

`internal/rulecatalog/sql_arguments_test.go` covers two pgx statements
with a positional argument, a `$n` only in the second statement, two
statements with `NamedArgs`, two statements under `QueryExecModeExec`,
a simple-protocol option followed by `QueryExecModeExec`, and a wrapper
declared in a package that imports pgx as positives. Near misses cover
several statements without arguments, one statement with a trailing
semicolon, several statements under `QueryExecModeSimpleProtocol`, after
`NamedArgs`, and under pgx v4 `QuerySimpleProtocol(true)`, an exec mode
held in a variable or a non-constant `QuerySimpleProtocol`, an empty
`NamedArgs`, `database/sql` with `$n` and with `?`, a wrapper declared
in a package that does not import pgx, and a `CREATE FUNCTION` whose
dollar-quoted body contains semicolons.

## False-Positive Boundary

A connection whose configured default exec mode is the simple protocol accepts
these calls. The rule cannot see that configuration, so such calls report; the
record settles this by documenting it in the rule's known limitations and
recommending the per-call `QueryExecModeSimpleProtocol` option, which states the
intent where the query is sent. No code in the monorepo or golib sets the simple
protocol as the default; applications A and B let a DSN's
`default_query_exec_mode` choose it, and the hit run found no multi-statement
call in either. A wrapper in a pgx-importing package that itself selects the
simple protocol would also report; the hit run found none.

## Hit Run

A read-only run covered all 10 modules in the private application monorepo at
`ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules on 2026-12-06.
`go-passkey` did not load because its tests still use `go-authentication/v2`;
every other module loaded. The run reported no findings. These mismatches fail
on every call, so code that has run once is already correct; the rule's value is
catching them before that first run, including in paths tests do not reach.

## Preset

`correctness`. Every report is a call that fails each time it runs on
PostgreSQL through pgx.

## Compatibility

A new rule in the default `correctness` preset; it adds findings for
projects using the default presets, so it ships in a minor release,
never a patch.

## Cost

Shares the `sqlscan` pass of the placeholder rule per call. No CFG or
SSA.
