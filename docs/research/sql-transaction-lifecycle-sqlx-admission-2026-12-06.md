# SQL Transaction Lifecycle Rules for sqlx, 2026-12-06

## Decision

Extend `sql-transaction-not-completed`,
`sql-transaction-used-after-completion` and
`statement-outside-transaction` to sqlx transactions (DEVELOP-6718).
Each rule keeps its preset and severity. Until now the three rules
skipped transactions from sqlx `Beginx` and `BeginTxx` on purpose,
because those are completed and handed on through the embedded
`*sql.Tx`, as `tx.Tx.Commit()` or `finish(tx.Tx)`, or through
`tx.Unsafe()`, and the rules did not follow either form. That reason
does not hold: `network-call-in-transaction` already followed
`tx.Tx.Commit()`, and both forms name the same database transaction as
`tx`.

## Defect And Sources

`sqlx.Tx` is `struct{ *sql.Tx; ... }`. Its `Commit` and `Rollback` are
the promoted `database/sql` methods, so every obligation and failure
mode of a `database/sql` transaction applies unchanged: a transaction
that is never completed holds its pooled connection and locks, and a
statement after `Commit` or `Rollback` fails with `sql.ErrTxDone`.
`tx.Unsafe()` returns a new `*sqlx.Tx` that wraps the same `*sql.Tx`, so
completing either completes both. `DB.MustBegin` and `DB.MustBeginTx`
panic instead of returning an error, so their transaction is open from
the next statement.

## Contract

- Acquisition: sqlx `Beginx` and `BeginTxx` on `sqlx.DB` and
  `sqlx.Conn`, through the shared `databaseBeginCall`, followed by the
  usual returning `err != nil` guard; and `DB.MustBegin` and
  `DB.MustBeginTx`, open from the statement after the acquisition.
- Identity: `tx.Tx` (the embedded field) and `tx.Unsafe()` are the same
  transaction as `tx` for every ownership decision. Completing through
  them completes `tx`; returning, storing, sending, capturing or passing
  them hands `tx` on, as `tx` itself would. The shared obligation helper
  resolves these views through `ownedValueObject`, which returns the
  plain identifier's object for every other expression, so rules that
  track other values are unchanged.
- Helper summaries: the parameter effect summaries that
  `internal/analysis` builds for project helpers resolve the same views,
  so a helper that receives an `*sqlx.Tx` and completes it through
  `tx.Tx.Commit()`, `tx.Unsafe().Rollback()` or `defer tx.Tx.Rollback()`
  guarantees completion for its caller. The effect-fact schema version is
  bumped to 21 so cached summaries are rebuilt.
- Deferred helpers: `sql-transaction-used-after-completion` no longer
  treats a deferred call, such as `defer finish(tx)`, as completing the
  transaction where it is registered. It runs when the function returns,
  after every statement the rule follows; before this change a statement
  after `defer finish(tx)` was reported for `database/sql` transactions
  too.
- Borrowing: a package-level sqlx function that receives a `*sql.Tx` or
  `*sqlx.Tx` as an interface parameter, such as `sqlx.Get(tx, &v, q)`,
  `sqlx.Select` or `sqlx.NamedExec`, runs a statement on it and keeps
  nothing. It leaves `sql-transaction-not-completed` open instead of
  counting as a hand-off, and counts as an operation for
  `sql-transaction-used-after-completion`.
- Operations: for `sql-transaction-used-after-completion`, every
  `*sqlx.Tx` method runs a statement except `BindNamed`, `DriverName`,
  `Rebind` and `Unsafe`, which only rewrite text or copy the value.
  Promoted `database/sql` methods are matched on their declared
  `*sql.Tx` receiver. The rule now runs in packages that import sqlx
  without importing `database/sql`.
- Pool statements: `statement-outside-transaction` watches a transaction
  begun on an `*sqlx.DB` and reports the promoted `database/sql`
  statement methods and sqlx `Get`, `Select`, `Queryx`, `QueryRowx`,
  `NamedExec`, `NamedQuery` and `MustExec`, with their `Context`
  variants, on the same pool expression.

## Fixtures

`internal/rulecatalog/sqlx_transaction_lifecycle_test.go` covers, for
`sql-transaction-not-completed`: transactions from `Beginx`, `BeginTxx`
on a `Conn` and `MustBegin` that are never completed, and ones only
borrowed by `sqlx.Get(tx, ...)` and `sqlx.Get(tx.Tx, ...)`, or passed
as a variadic query argument the stub's effect summary shows is kept by
nobody; and as near
misses, completion through `Commit`, sending `tx.Tx` on a channel,
`MustBegin` results assigned to `_` or a field or in unreachable code, `tx.Tx.Commit()`, a deferred
`tx.Tx.Rollback()`, a helper receiving `tx.Tx`, `tx.Unsafe().Commit()`,
`tx = tx.Unsafe()` followed by `Commit`, an `Unsafe` alias, returning
or storing `tx.Tx`, a method value `tx.Tx.Commit`, `MustBeginTx` with a
deferred rollback, and `MustBegin` inside a loop that commits each
iteration. For `sql-transaction-used-after-completion`, in a package
without a `database/sql` import: a promoted `Exec`, sqlx `Get` and
`Select`, and `sqlx.Get(tx, ...)` after completion, including
completion through `tx.Tx` and `tx.Unsafe()`, and a `MustBegin`
transaction; and as near misses, statements before `Commit`, `Rebind`
and `Unsafe` after `Commit`, and a `MustBegin` per loop iteration. For
`statement-outside-transaction`: `db.Get` and the promoted `db.Exec`
on the pool while a `Beginx` or `MustBegin` transaction is open; and as
near misses, statements on the transaction and a pool statement after
`tx.Tx.Commit()`. The existing network-call fixture now pins that the
lifecycle rules track sqlx transactions too.
`internal/rulecatalog/sqlx_transaction_helpers_test.go` adds helpers that
complete an `*sqlx.Tx` through `tx.Tx.Commit()`, `tx.Unsafe().Rollback()`
and `defer tx.Tx.Rollback()`, and a `database/sql` `defer finish(tx)`
followed by a statement, none of which any transaction rule reports;
`finish(tx.Tx)` and `tx.Unsafe().Commit()` followed by a network call,
which `network-call-in-transaction` does not report; a `MustBegin` that
ends an `if` block and is never completed, which is reported; and a
lookalike package `example.com/networktransaction/fake/sqlx` with the
same API, which no rule reports.

## Hit Run

The three rules ran read-only over every module in `~/Developer/mono`
(`apps` and `tools`, without `apps/ship` and `apps/rate`, which are being
reworked) and `~/Developer/golib`, with the binary from `origin/main` and
with this change. Both runs produced identical findings, 263 modules
each. No module in either corpus imports `github.com/jmoiron/sqlx`, so
the change adds no findings there; the fixtures carry the evidence.

## Preset

Unchanged. `sql-transaction-not-completed` and
`sql-transaction-used-after-completion` stay in `correctness` and
`statement-outside-transaction` stays in `suspicious`: the sqlx forms
are the same defects the rules already report, with the same
precision.

## Compatibility

This widens rules in the default `correctness` preset, so it can add
findings to code that passed before and ships in a minor release.
Code that newly reports migrates the same way as `database/sql` code:
`defer tx.Rollback()` after the acquisition, or moving statements onto
the transaction.

## Known Limitations

- Package-level sqlx functions that receive the pool, such as
  `sqlx.Get(db, &v, q)`, are not reported by
  `statement-outside-transaction`.
- `sqlx.Conn` has no `MustBegin`; wrappers returning `*sqlx.Tx` are not
  followed, as for `database/sql`.
- `network-call-in-transaction` does not yet track `MustBegin`
  transactions.
