# `statement-outside-transaction` Rule Admission, 2026-12-05

## Decision

Admit `statement-outside-transaction` to the opt-in `suspicious` preset
at warning severity. The control-flow rule reports a `Query`,
`QueryRow`, `Exec`, `SendBatch` or `CopyFrom` call on a `*pgxpool.Pool`,
or a `Query`, `QueryRow`, `Exec` or `Prepare` call (with or without
`Context`) on a `*sql.DB`, made on the same pool expression that began
a still-open transaction in the same function. Generated files and
ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

A transaction holds one pooled connection for its whole life. pgxpool
and `database/sql` hand every pool-level statement whatever connection
is free, so a statement issued on the pool while the transaction is
open runs on a second connection. It does not see the transaction's
uncommitted writes, its own writes commit independently of the
transaction and survive a rollback, and its locks can conflict with the
transaction's. When the pool has one connection, or concurrent requests
that each hold a transaction have drained it, the statement waits for a
connection that only the waiting function can release, and the request
deadlocks until its context expires. The pgxpool and `database/sql`
documentation both describe transactions as bound to one connection and
pool methods as acquiring any free connection.

No standard analyzer, Staticcheck check or golangci-lint linter reports
this.

## Contract

Transactions are the ones `sql-transaction-not-completed` tracks: a
call returning `(pgx.Tx, error)` or a `database/sql` `Begin` method,
followed by a returning `err != nil` guard. The pool to watch is the
receiver of that `Begin` call when it is an identifier or a chain of
field selections, such as `pool` or `s.pool`, with static type
`*pgxpool.Pool` or `*sql.DB`. From the guard, the rule walks the shared
control-flow graph and reports each statement call whose receiver is the
same expression path on the same root variable, until the path commits,
rolls back, transfers or replaces the transaction. A deferred `Rollback`
runs at return and does not end the transaction early. Statements in
deferred calls, goroutines and function literals are not reported. A
call reached while two transactions on the same pool are open is
reported once.

## Fixture

`internal/rulecatalog/pgx_pool_usage_test.go` uses a stub pgx v5 module.
Positives cover `pool.Exec` between `tx.Exec` and `tx.Commit`,
`s.pool.QueryRow` while a `BeginTx` transaction is open,
`db.ExecContext` on a `*sql.DB` with a deferred rollback, and a loop of
`pool.Exec` while two transactions are open. Near misses cover a
statement after `Commit`, a statement after `Rollback` on the failure
branch, a statement on a different pool, `Ping`, statements in a
goroutine, a deferred call and a function literal, a transaction
returned to the caller, and a pool reached through an index expression.

## False-Positive Boundary

A statement that must commit regardless of the transaction, such as an
audit row that should survive a rollback, is deliberate and reports. A
suppression on that line records the intent. The rule does not follow a
copy of the pool in another variable, a pool passed to a helper, or a
wrapper around the pool, so those shapes are false negatives.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module. Six modules in `go-scim`, `go-passkey` and `go-identity`
fail to load for unrelated dependency reasons and were not analyzed.
The run reported no findings: our code consistently issues statements
on the transaction while it is open.

## Preset

`suspicious`. The defect is real and the rule produced no noise, but
deliberate out-of-transaction writes exist, so it stays opt-in until
broader dogfood shows it can join `correctness`.

## Compatibility

A new rule in an opt-in preset. It adds findings only for projects that
enable `suspicious` and ships in a minor release.

## Cost

One walk of the control-flow graph per tracked transaction, stopping at
the first completion on each path. No SSA.

## Revisit Triggers

Follow pool copies and helpers that receive the pool if dogfood shows
missed cases. Consider `correctness` once more codebases run clean.
