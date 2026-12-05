# `sql-transaction-not-completed` pgx v5 Extension Admission, 2026-12-05

## Decision

Extend `sql-transaction-not-completed` to pgx v5 transactions and keep it
in the default `correctness` preset at warning severity. The rule now
tracks a `pgx.Tx` returned by `pgx.Conn.Begin`, `pgx.Conn.BeginTx`,
`pgxpool.Pool.Begin`, `pgxpool.Pool.BeginTx`, `pgxpool.Conn.Begin`,
`pgxpool.Conn.BeginTx`, and the savepoint form `pgx.Tx.Begin` (and
`pgxpool.Tx.Begin`). As for `database/sql`, the acquisition must be
followed by a conventional returning `err != nil` guard, and every
normally returning path must reach `Commit(ctx)` or `Rollback(ctx)`, a
deferred call to either, a helper whose effect summary guarantees
completion, or a conservative ownership transfer.

Extending the existing rule is the cleaner boundary. The obligation,
the control-flow search, the helper-effect facts and the returned-alias
contracts are identical; only method identity and the context argument
differ. Interprocedural helper summaries now recognize pgx `Commit` and
`Rollback` with a context argument as transaction completion, so a
local helper that rolls back a pgx transaction is not reported as a
borrow.

## Defect And Sources

The pgx v5 documentation for `Tx` says a transaction must be ended with
`Commit` or `Rollback`, and recommends `defer tx.Rollback(ctx)` right
after `Begin` because `Rollback` after a successful `Commit` is a safe
no-op that returns `pgx.ErrTxClosed`. A transaction from `pgxpool`
holds its pooled connection until it ends. A path that returns without
ending it keeps that connection checked out, keeps row locks and the
snapshot open, and leaves the session idle in transaction until the
server's `idle_in_transaction_session_timeout`, if one is set. Under load
this exhausts the pool. A savepoint from `Tx.Begin` left open is
released only when the outer transaction ends.

`pgx.BeginFunc` and `pgx.BeginTxFunc` complete the transaction around a
callback and are not candidates.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses a stub pgx v5 module.
Positives cover `pgxpool.Pool.Begin` with no completion, `BeginTx` with
completion on only one branch, `pgx.Conn.BeginTx`, `pgxpool.Conn.Begin`,
a savepoint from `pgx.Tx.Begin`, and a transaction passed to an imported
helper that only borrows it. Near misses cover `defer tx.Rollback(ctx)`
with a final `Commit`, `Commit` and `Rollback` on separate branches, an
imported helper that calls `Rollback(ctx)`, returning the transaction,
a callback-managed transaction, and a local type with a `Begin` method
returning `pgx.Tx`. A second fixture imports only `pgxpool`, because
`Pool.Begin` hands out a `pgx.Tx` without the package importing pgx; the
rule's import gate now admits `pgx` and `pgxpool` as well as
`database/sql`. The existing `database/sql` and helper-effect fixtures
still pass unchanged.

Mono already enforces a deferred rollback for these same pgx and
`database/sql` entry points through the configurable
`lifecycle/transaction-rollback` policy analyzer. The built-in rule
gives every other consumer the same protection without configuration,
and it accepts an explicit `Commit` or `Rollback` on each path as well
as a deferred one.

## False-Positive Boundary

The rule tracks only the direct acquisition variable. A transaction
stored into a struct field and completed through that field is still
reported unless the store is followed by a recognized completion or
transfer, as for `database/sql`. A savepoint whose enclosing transaction
is always rolled back on error is reported on error paths even though
the outer rollback discards it; a deferred `Rollback` on the savepoint
states the intent and silences the finding at no runtime cost.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module. The run before the change produced no findings for this
rule. Six modules in `go-scim`, `go-passkey` and `go-identity` fail to
load for unrelated dependency reasons and were not analyzed. Mono has
about 47 pgx `Begin` and `BeginTx` call sites outside tests, and none
reports, so its transactions already end on every path. After the
change, one finding appeared:

| Location | Classification |
| --- | --- |
| `go-identity/postgres/scim_bulk_component.go:116` at `fbf8a038` | Savepoint `domain` from `tx.Begin` is left open on error returns inside the member loop. The enclosing root transaction has a deferred rollback, so the savepoint is discarded and nothing leaks. True by contract, harmless here; `defer domain.Rollback(execution)` would state the intent. |

## Preset

Keep `correctness`. Mono's policy sets `presets = []` and does not
select this rule, so its gate is unchanged. The pgx hit run adds one finding across all of mono
and golib, and that finding is accurate about the code even though the
surrounding rollback makes it harmless.

## Cost

The change adds receiver and package comparisons to the existing
acquisition and completion matchers and widens the import gate. It adds
no traversal, CFG construction or SSA.

## Revisit Triggers

Track transactions stored into fields when dogfood shows missed leaks
through owning structs. Extend `sql-transaction-used-after-completion`
to pgx in its own change if use-after-commit appears in pgx code.
