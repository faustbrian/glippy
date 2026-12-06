# `pgx-listen-on-pool` Rule Admission, 2026-12-05

## Decision

Admit `pgx-listen-on-pool` to the default `correctness` preset at
warning severity. The types-tier rule reports constant query text
containing a `LISTEN` or `UNLISTEN` statement passed to `Exec`,
`Query`, `QueryRow` or their `Context` variants on a method declared by
`pgxpool.Pool` or `database/sql.DB`, including methods promoted through
embedding. The text is read with the shared `internal/sqlscan`
scanner, so any statement of a multi-statement text counts, and words
inside comments and string constants do not.
Generated files and ill-typed packages are excluded, and no fix is
offered.

## Defect And Sources

Postgres delivers notifications only to the session that ran `LISTEN`.
A pool runs each statement on whichever connection is free and returns
it right after, so the subscription lands on a connection that nothing
reads notifications from. That connection is later handed to unrelated
work while still subscribed, and a `WaitForNotification` call on
another connection never sees the notifications. pgx v5 documents
`WaitForNotification` on `*pgx.Conn` and recommends acquiring a pool
connection with `Acquire` and holding it, or using a dedicated
connection, for listening.

## Fixture

`internal/rulecatalog/pgx_listen_null_test.go` uses a stub pgx v5
module. Positives cover `LISTEN` through a named constant on
`pgxpool.Pool.Exec`, a lowercase `unlisten *` with leading spaces on
`sql.DB.ExecContext`, and `LISTEN` after a line comment on a method
promoted from an embedded pool, a lowercase `listen` as the second
statement after `SET`, and `sql.DB.Query`. Near misses cover `LISTEN` on
a `pgx.Conn` and on an acquired `pgxpool.Conn`, `NOTIFY` on the pool,
`LISTEN` only inside a string constant and a block comment,
`sql.DB.Prepare`, which runs nothing, an empty statement, a
non-constant query, and an unrelated method.

## False-Positive Boundary

None known: a `LISTEN` sent through a pool method is never read on the
connection that holds it. An `UNLISTEN` sent through a pool does not
subscribe anything; it unsubscribes whichever idle connection runs it,
not the listening one, so the rule reports it with its own message.

False negatives: wrappers around a pool; `LISTEN` inside a pgxpool or
`database/sql` transaction that is then committed, which leaves the
subscription on the pooled connection; `LISTEN` on an acquired
`pgxpool.Conn` that is released without waiting for notifications;
pgx v4's `pgxpool`; and `LISTEN` passed to `Prepare`.

## Hit Run

A read-only run covered every module in the private application monorepo at
`ae64a43e27` and every `~/Developer/golib` `go-*` module. A rerun on 2026-12-06
with the `sqlscan`-based reader, where only `go-passkey` was unloadable because
of a type error in its tests, also reported no findings.

## Preset

`correctness`.

## Compatibility

A new rule in the default `correctness` preset; it ships in a minor
release, never a patch.

## Cost

One method lookup per call and one `sqlscan.Scan` of a constant query
argument. No CFG or SSA.
