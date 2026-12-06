# `sql-multi-statement-arguments` Rule Admission, 2026-12-05

## Decision

Admit `sql-multi-statement-arguments` to the default `correctness`
preset at warning severity. The types-tier rule reads constant query
text passed to the same calls as `sql-placeholder-mismatch` and reports
when it contains more than one statement and at least one argument is
bound. A call that selects `pgx.QueryExecModeSimpleProtocol`, or pgx
v4's `QuerySimpleProtocol(true)`, is not reported. Generated files and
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
function body containing semicolons do not count; incomplete text is
skipped. Bound arguments follow `sql-placeholder-mismatch`: leading pgx
options are not arguments, and a `NamedArgs` or `StrictNamedArgs` value
binds one argument per distinct `@name`, so an empty rewrite leaves no
argument and pgx uses the simple protocol. A `QueryExecMode` held in a
variable or returned by a call is unknown and skips the call. Outside
pgx-declared methods the text counts as PostgreSQL only when it uses a
`$n` placeholder or a pgx named-argument type, because other databases'
drivers may accept several statements.

## Fixture

`internal/rulecatalog/sql_arguments_test.go` covers two pgx statements
with a positional argument, a `$n` only in the second statement, two
`database/sql` statements with an argument, two statements with
`NamedArgs`, and two statements under `QueryExecModeExec` as positives.
Near misses cover several statements without arguments, one statement
with a trailing semicolon, several statements under
`QueryExecModeSimpleProtocol` and pgx v4 `QuerySimpleProtocol(true)`, an
exec mode held in a variable or a non-constant `QuerySimpleProtocol`,
an empty `NamedArgs`, `?` placeholders on `database/sql`, and a `CREATE
FUNCTION` whose dollar-quoted body contains semicolons.

## False-Positive Boundary

A connection whose configured default exec mode is the simple protocol
accepts these calls, and the rule cannot see that configuration, so such
calls report. That configuration is rare and the per-call option states
the intent.

## Hit Run

A read-only run covered all 10 modules under `~/Developer/mono/apps`
at `ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules on
2026-12-06. `go-passkey` did not load because its tests still use
`go-authentication/v2`; every other module loaded. The run reported no
findings. These mismatches fail on every call, so code that has run once
is already correct; the rule's value is catching them before that first
run, including in paths tests do not reach.

## Preset

`correctness`. Every report is a call that fails each time it runs.

## Compatibility

A new rule in the default `correctness` preset; it adds findings for
projects using the default presets, so it ships in a minor release,
never a patch.

## Cost

Shares the `sqlscan` pass of the placeholder rule per call. No CFG or
SSA.
