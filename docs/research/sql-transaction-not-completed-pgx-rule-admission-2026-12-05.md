# `sql-transaction-not-completed` pgx v5 Extension Admission, 2026-12-05

## Decision

Extend `sql-transaction-not-completed` to pgx v5 transactions and keep it in the
default `correctness` preset at warning severity. The rule now treats the result
of any function or method whose name starts with `begin`, in any letter case,
and that returns `(pgx.Tx, error)` as a transaction the caller owns. That covers
`pgx.Conn.Begin` and `BeginTx`, `pgxpool.Pool` and `pgxpool.Conn` `Begin` and
`BeginTx`, savepoints from `pgx.Tx.Begin` and `pgxpool.Tx.Begin`, methods
promoted from an embedded pool, and the application interfaces and wrappers that
real code puts in front of the pool, such as the `BeginTx` methods in the
monorepo's application A bootstrap. As for `database/sql`, the acquisition must
be followed by a conventional returning `err != nil` guard, and every normally
returning path must reach `Commit(ctx)` or `Rollback(ctx)`, a deferred call to
either, a helper whose effect summary guarantees completion, or a conservative
ownership transfer.

`database/sql` acquisitions stay limited to `DB.Begin`, `DB.BeginTx` and
`Conn.BeginTx`, but they now match on the method's declared receiver,
so a `Begin` promoted through `struct{ *sql.DB }` counts. The former
direct-import gate is gone; type information alone decides, so a
package that reaches either API only through another package's types is
checked too.

Extending the existing rule is the cleaner boundary. The obligation,
the control-flow search, the helper-effect facts and the returned-alias
contracts are identical; only acquisition identity and the context
argument differ. Helper effect summaries recognize pgx `Commit` and
`Rollback` with a context argument as completion through the shared
`rules.CompletesTransaction`, so a local helper that rolls back a pgx
transaction is not reported as a borrow.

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

The private application monorepo already enforces a deferred rollback for the
concrete pgx and `database/sql` entry points through the configurable
`lifecycle/transaction-rollback` policy analyzer. The built-in rule gives every
other consumer the same protection without configuration, reaches wrappers that
the policy's symbol list does not name, and accepts an explicit `Commit` or
`Rollback` on each path as well as a deferred one.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses a stub pgx v5 module.
Positives cover `pgxpool.Pool.Begin` and `BeginTx`, `pgx.Conn.Begin` and
`BeginTx`, `pgxpool.Conn.Begin` and `BeginTx`, savepoints from
`pgx.Tx.Begin` and `pgxpool.Tx.Begin`, a local wrapper method, an
interface method, a method promoted from an embedded `*pgxpool.Pool`, a
transaction passed to an imported helper that only borrows it, and a
package that imports only `pgxpool`. A further fixture covers a
`database/sql` `Begin` promoted through an embedded `*sql.DB` in a
package that does not import `database/sql`. Near misses cover
`defer tx.Rollback(ctx)` with a final `Commit`, `Commit` and `Rollback`
on separate branches, an imported helper that calls `Rollback(ctx)`,
returning the transaction, a callback-managed transaction, a
`pgx.BeginFunc` callback, a transaction stored into a struct field, a
`Tx()` getter method, a `txFromContext` function, and a call through a
function value. A lowercase `beginTx` wrapper is a positive.
The existing `database/sql` and helper-effect fixtures pass unchanged.

## False-Positive Boundary

A function named `Begin...` or `begin...` that returns `(pgx.Tx, error)` is assumed to
start a transaction the caller owns. The name prefix keeps getters such
as `Tx()`, `Current()` or `TxFromContext()`, which hand out a
transaction owned elsewhere, out of this default-preset rule. The cost
is a false negative for wrappers named otherwise, such as `StartTx` or
`NewTx`, and for calls through a function value. `database/sql`
wrapper functions or interface methods returning `(*sql.Tx, error)` are
not followed at all.

A transaction stored into a struct field, captured by a closure, sent
on a channel or passed to a helper outside the selected modules is a
conservative ownership transfer. Every path after such a store is
treated as complete, so a leak through an owning struct is a false
negative, not a report.

## Hit Run

A read-only run with only this rule enabled covered every module in the private
application monorepo at `ae64a43e27` and every `~/Developer/golib` `go-*`
module. Six modules in `go-scim`, `go-passkey` and `go-identity` fail to load
for unrelated dependency reasons and were not analyzed. The run before the
change produced no findings for this rule. After the change one finding
appeared. The monorepo's pgx transactions, including those begun through the
application A bootstrap wrappers, produced none.

| Location | Classification |
| --- | --- |
| `go-identity/postgres/scim_bulk_component.go:116` at `fbf8a038` | False positive on an infeasible path. The savepoint `domain` is stored into each work's state field in the first `range works` loop, which transfers ownership. The only path that keeps the obligation open skips that loop with zero iterations, but `works[0]` is read earlier in the function, so `works` is never empty there. |

The same function also shows the false negative described above: after
the field store, error returns inside the member loop leave the savepoint
open, and the rule treats them as transferred. The enclosing root
transaction's deferred rollback discards the savepoint on those paths, so
nothing leaks.

## Preset

Keep `correctness`. The monorepo's policy sets `presets = []` and does not
select this rule, so its gate is unchanged. The pgx hit run adds one finding
across all of the monorepo and golib.

## Compatibility

This widens a rule in the default `correctness` preset, so it can add
findings to code that passed before and ships only in a minor release,
never a patch. Code that newly reports migrates by adding
`defer tx.Rollback(ctx)` after the acquisition guard, which is safe after
`Commit`, or by suppressing a deliberate hand-off with
`//glippy:ignore sql-transaction-not-completed`. Removing the import gate
also newly reports `database/sql` transactions in packages that reach
`Begin` through another package's types, such as an embedded `*sql.DB`,
or that import only pgx.

## Cost

The change adds a result-signature check and declared-receiver
comparisons to the existing acquisition and completion matchers. Without
the import gate the candidate scan now runs in every package, but it is a
single statement walk that stops at assignments from calls. It adds no
CFG construction or SSA.

## Revisit Triggers

Track transactions stored into fields when dogfood shows missed leaks
through owning structs. Extend `sql-transaction-used-after-completion`
to pgx in its own change if use-after-commit appears in pgx code.
