# `pgx-rows-not-closed` Rule Admission, 2026-12-05

## Decision

Admit `pgx-rows-not-closed` to the default `correctness` preset at
warning severity. The control-flow rule tracks a locally acquired value
of the exact type `pgx.Rows` and reports when a normally returning path
reaches neither `Close`, nor a false result from `Next` on the same
identifier, nor an ownership transfer. Generated files and ill-typed
packages are excluded, and no fix is offered.

This is a new rule rather than an extension of `resource-not-closed`.
That rule only treats `Close() error` methods as resources, it sits in
the opt-in `suspicious` preset, and pgx rows need two pgx-specific
discharges it does not have: `Next` returning false closes the rows,
and a call that receives both the rows and the query error takes over
the whole acquisition.

## Defect And Sources

The pgx v5 `Rows` documentation says rows must be closed before the
underlying connection can be used again, that `Close` is safe to call
more than once, and that `Next` closes the rows automatically when it
returns false. Rows from a `pgxpool.Pool` keep their pooled connection
checked out until then. A path that returns early, most often on a
`Scan` error inside the loop, therefore keeps the connection out of the
pool. Each leak removes one connection for the life of the process, and
once the pool is empty every `Acquire` and every query waits until its
context expires. On a single `pgx.Conn` the next statement fails with
"conn busy" instead.

golangci-lint's `sqlclosecheck` covers this class for `database/sql`
and pgx, but it is not part of our lint floor, and it only checks that
a `Close` call exists rather than that every path reaches one. The
compiler and the default vet catalog have no equivalent.

## Contract

Candidates come from a single-call assignment or a one-spec initialized
`var` declaration whose call result has the exact type `pgx.Rows`, so
both `Query` on any pgx or pgxpool receiver and local helpers returning
`pgx.Rows` start an obligation. The obligation starts after a
conventional `err != nil` guard that returns. When the acquisition is
the last statement of an `if` or `else` branch, the statements after the
`if` statement follow it, so a query made in each branch shares the
guard written after the branches.

These discharge the obligation on a path: a direct or deferred
`rows.Close()`; the false edge of a `rows.Next()` or `!rows.Next()`
condition, because pgx closes the rows itself; a selected-module helper
whose effect summary guarantees `Close`; returning, storing or capturing
the rows; passing the rows to a helper outside the selected modules,
which covers `pgx.CollectRows`, `pgx.CollectOneRow`, `pgx.ForEachRow`
and the other collectors; and passing the rows together with the
acquisition's error to one call, which hands the callee the decision
whether a failed query needs closing. A `break` out of a `Next` loop
does not discharge, since the rows stay open.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses a stub pgx v5 module.
Positives cover a `Scan` error returning from inside the loop, a `break`
out of the loop, rows that are never read, rows passed to a selected
helper that only borrows them, and a query in each branch of an
`if`/`else` without a later close. Near misses cover `defer
rows.Close()`, a loop drained to completion, a single-row `!rows.Next()`
read followed by `Close`, `pgx.CollectRows`, `pgx.ForEachRow`, a
selected helper that closes the rows, returning the rows, a shared guard
after an `if`/`else if`/`else` chain followed by a deferred close, a
helper that receives the rows and the query error, and a local type with
`Next` and `Close` methods. Further fixtures pin metadata, generated
files and a `database/sql`-only package.

## False-Positive Boundary

A `Next` result stored in a variable before it is tested does not
discharge, because the rule only reads direct conditions. Rows stored in
a struct field transfer ownership conservatively, which favors missed
leaks over noise. A helper that iterates borrowed rows to completion but
does not close them is reported at the caller, because the summary sees
no `Close`.

## Hit Run

HITRUN_ROWS

## Preset

`correctness`. HITRUN_ROWS_PRESET

## Cost

One candidate pass over the function's statements, one parent map for
`if` branches, and the shared obligation walk per candidate. No SSA.

## Revisit Triggers

Recognize a stored `Next` result if the go-identity cursor shape recurs.
Teach parameter-effect summaries that a helper which closes the rows on
every path where its error parameter is nil completes the obligation,
which would make the rows-plus-error hand-off unnecessary.
