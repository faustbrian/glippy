# `pgx-rows-not-closed` Rule Admission, 2026-12-05

## Decision

Admit `pgx-rows-not-closed` to the default `correctness` preset at
warning severity, as a preventive rule: every report is a path on which
pgx rows are still open when the function returns normally, which keeps
a connection checked out by construction. The control-flow rule tracks a
locally acquired value of the exact type `pgx.Rows` and reports when a
normally returning path reaches neither `Close`, nor a point at which pgx
closes the rows itself, nor an ownership hand-off. Generated files and
ill-typed packages are excluded, and no fix is offered.

This is a new rule rather than an extension of `resource-not-closed`.
That rule only treats `Close() error` methods as resources, it sits in
the opt-in `suspicious` preset, and pgx rows need pgx-specific
discharges it does not have.

## Defect And Sources

The pgx v5 `Rows` documentation says rows must be closed before the
underlying connection can be used again and that `Close` is safe to
call more than once. pgx also closes rows itself: `Next` closes them
when it returns false, and `Scan` and `Values` close them when they fail
(`rows.go` in pgx v5, and `pgxpool/rows.go` for pool rows, which release
the connection at the same points). Rows from a `pgxpool.Pool` keep their
pooled connection checked out until one of these happens. A path that
returns while the rows are still open, such as a validation error
inside the loop after a successful `Scan`, keeps the connection out of
the pool. Each leak removes one connection for the life of the process,
and once the pool is empty every `Acquire` and every query waits until
its context expires. On a single `pgx.Conn` the next statement fails
with "conn busy" instead.

golangci-lint's `sqlclosecheck` covers this class for `database/sql`
and pgx, but it is not part of our lint floor, and it only checks that a
`Close` call exists rather than that every path reaches one. The
compiler and the default vet catalog have no equivalent.

## Contract

Candidates come from a single-call assignment or a one-spec initialized
`var` declaration whose call result has the exact type `pgx.Rows`, so
both `Query` on any pgx or pgxpool receiver and local helpers returning
`pgx.Rows` start an obligation. When the acquisition is the last
statement of an `if` or `else` branch, the statements after the `if`
statement follow it, so a query made in each branch shares the guard
written after the branches.

These discharge the obligation on a path:

- a direct or deferred `Close()` on the rows variable, including when
  the variable is declared with a narrower local interface, because the
  value still dispatches to pgx;
- the edge on which the acquisition's error, unchanged since the query,
  is non-nil, whatever the guard's shape (`return`, `continue`, `break`
  or `goto`) and whatever statements come between the query and the
  guard; conjunctions, disjunctions and negations in the condition are
  followed;
- the edge on which a direct `rows.Next()`, or a variable declared from
  it and never reassigned, is false, provided the rows variable has not
  been assigned again since that variable was declared;
- the edge on which an error assigned from `rows.Scan` or `rows.Values`
  in the statement directly before the condition, including an `if`
  initializer, is non-nil;
- a selected-module helper whose effect summary guarantees `Close`, or
  one that calls `Next` on its `pgx.Rows` parameter: pgx closes the rows
  once `Next` returns false, so a helper that iterates them takes over
  the obligation;
  returning, storing or capturing the rows; and passing the rows to a
  helper outside the selected modules, which covers `pgx.CollectRows`,
  `pgx.CollectOneRow`, `pgx.ForEachRow` and the other collectors;
- passing the rows together with the still-unchanged acquisition error
  to one call, when the callee's summary is unknown or closes or
  transfers the rows on some path. A callee whose summary is known and
  never closes the rows only borrows them, and the obligation stays.

Only `err != nil` and `err == nil` prove that the acquisition failed.
Guards such as `errors.As(err, &pgErr)`, `errors.Is(err, target)` or a
`switch err` placed before the nil check are not recognized, so rows
guarded only by them are reported; the rule's known limitations list
these shapes.

A `break` out of a `Next` loop does not discharge, since the rows stay
open. `unchecked-rows-error` reports the same `break` shape when the rows
come from a `RETURNING` query and `Err` is checked before `Close`; the
two rules describe different consequences of one missing `Close`.

The rule surfaced one gap in the shared parameter-effect summaries: a
helper that forwarded a parameter to a callee that closes it on some
paths but not all was summarized as a proven borrow. The forwarding
summary now records the callee's kinds without ending the path, so the
forward closes the rows on some path and counts as a hand-off, while a
later unconditional `Close` on the same path still makes the summary
guarantee it. Iterating a `pgx.Rows` parameter with `Next` is recorded
as a transfer. The effect fact schema version moved to 19.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses a stub pgx v5 module.
Positives cover a non-`Scan` early return after a successful `Scan`, rows
and their error handed to a helper whose summary never closes them, a
`err == nil && ready` guard whose false branch returns with the rows
open, a
`break` out of the loop, rows that are never read, rows passed to a
selected helper that only borrows them without iterating them, rows
reacquired after a stored `Next` result was taken, and a query in each branch of an
`if`/`else` without a later close. Near misses cover a `Scan` error
returned from inside the loop, a `Values` error assigned before its
guard, a stored `Next` result, an error guard that continues a loop, a
guard after an intervening call, a method reader that reassigns the
error in the same statement, a helper that forwards the rows to a
maybe-closing helper, same-package and cross-package helpers that drain
the rows with `Next` (`scanIDs`), `defer rows.Close()`, a loop drained to
completion, a single-row `!rows.Next()` read followed by `Close`,
`pgx.CollectRows`, `pgx.ForEachRow`, a selected helper that closes the
rows, returning the rows, a shared guard after an `if`/`else if`/`else`
chain, rows held in a narrower local interface, and a local type with
`Next` and `Close` methods. Further fixtures pin metadata, generated
files and a `database/sql`-only package. Each discharge was checked by
removing it and seeing a fixture fail.

## False-Positive Boundary

The rule is designed so that a report is a real leak. Its remaining
imprecision runs the other way: rows stored in a struct field, captured
by a closure, or passed to a helper outside the selected modules
transfer ownership conservatively and are not followed, so leaks through
them are false negatives. A helper that calls `Next` on its
`pgx.Rows` parameter is treated as the owner even when it reads only
some rows, such as `if !rows.Next() { ... }` followed by `rows.Scan`
and a return, or a return inside the `Next` loop. The leak then sits in
the helper, and the caller is not reported.

## Hit Run

A read-only run with this rule and `pgx-conn-not-released` enabled covered every
module under the private application monorepo at `ae64a43e27` and every
`~/Developer/golib` `go-*` module. Six modules in `go-scim`, `go-passkey` and
`go-identity` fail to load for unrelated dependency reasons and were not
analyzed.

The first run reported 31 findings, none of them a leak, and each shape
is now handled by the contract above:

- a query in each branch of an `if`/`else` with one error guard after the
  branches (an application's `legacyimport` adapters, go-organization's
  `dynamic_role.go`);
- rows passed with the query error to a reader helper that closes them
  only when the error is nil, directly or through a second helper
  (go-scim's `managed_connection_deletion_*` stores, go-organization's
  `provider_role_grants_write.go`);
- rows held in a narrower local interface and closed through it (the same
  application);
- a stored `Next` result (go-identity's `work.go`).

The final run reports no findings.

## Preset

`correctness`, as a preventive rule. Every possible report is a path on which
the rows are open at a normal return, which is a leak by construction, and the
hit run over all of the private application monorepo and golib produces no false
positives. The private application monorepo's policy sets `presets = []` and
does not select this rule, so its gate is unchanged until the policy opts in.

## Compatibility

This is a new rule in the default `correctness` preset, so it can add
findings to code that passed before and ships in a minor release, never
a patch. Code that reports adds `defer rows.Close()` after the query
guard, collects with `pgx.CollectRows`, or suppresses a deliberate
hand-off with `//glippy:ignore pgx-rows-not-closed`.

The parameter-effect changes reach other lifecycle rules. A summary that
used to stop at a partial callee now keeps that callee's kinds and
continues, which removes `resource-not-closed` findings for helpers that
forward to a maybe-closing callee and then close unconditionally, such
as a `Shutdown` method that calls `flushOrClose` and then `Close`, or a
`t.Cleanup` callback that does the same. The new `Release` kind is only
recorded without ending the summary for a value whose type also has
`Close`, so a later `Close` still counts. Regression fixtures pin the
receiver, cleanup and release-then-close shapes.

## Cost

One candidate pass over the function's statements, one parent map for
`if` branches, one assignment scan for the acquisition error and stored
`Next` results, and the shared obligation walk per candidate. No SSA.

## Revisit Triggers

Follow rows stored in owning structs if dogfood shows leaks through that
shape.
