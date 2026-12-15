# SQL Transaction Not Committed Rule Admission, 2026-12-07

## Decision

Admit `sql-transaction-not-committed` (DEVELOP-6736) to the
`correctness` preset at `warn`. It reports a transaction that runs a
write and reaches a successful return without Commit, a transaction that
is committed before a return of a proven non-nil error, and a Commit
whose error is dropped.

## Problem

`sql-transaction-not-completed` proves only that every normally
returning path ends a transaction with Commit or Rollback. A deferred
Rollback ends it on every path, so a function that defers Rollback,
writes, and returns nil without ever calling Commit passes that rule,
and every write is rolled back when the function returns. The rule's
own "Correct" `database/sql` example had this defect: `defer
tx.Rollback()`, then `Exec`, then `return err`, with no Commit. The
reverse is wrong too: a function that commits and then returns an error
tells its caller the work failed after it became durable, and a caller
that retries repeats it.

## Existing Coverage

`sql-transaction-not-completed` and `sql-transaction-used-after-completion`
check completion and use after completion, not whether completion was a
Commit. `discarded-error` (suspicious) and `blank-error-discard`
(restriction) report a dropped error from any call, including Commit,
but neither is enabled by default and neither knows whether the
transaction is owned. No rule checks the commit decision itself.

## Contract

- Transactions: the candidates `sql-transaction-not-completed` tracks,
  through the shared `sqlTransactionCandidates` and `databaseBeginCall`:
  pgx and pgxpool `Begin` calls and wrappers returning `(pgx.Tx, error)`,
  `database/sql` `DB.Begin`, `DB.BeginTx` and `Conn.BeginTx`, sqlx
  `Beginx` and `BeginTxx` followed by a returning `err != nil` guard,
  and sqlx `MustBegin` and `MustBeginTx`. On an `*sqlx.Tx`, `tx.Tx` and
  `tx.Unsafe()` are the same transaction through `OwnedValueObject`.
  `pgx.BeginFunc` and `pgx.BeginTxFunc` callbacks are not candidates.
- Path walk: the rule walks the shared control-flow graph from the
  acquisition with a small state per path: open, committed, or settled;
  whether a write ran; whether a Rollback was deferred; the variable a
  Commit was assigned to; which error variables the path proved non-nil;
  and whether the path proved any error non-nil at all, which stays set
  when the variable is reassigned. Conditions refine that state per
  edge: comparisons with nil and with package sentinel errors, combined
  with `!`, `&&` and `||`, `switch err` cases, and true `errors.Is` and
  `errors.As` tests. Facts about variables that left scope are dropped,
  so paths that differ only in them share one state.
- Writes: `Exec`, `ExecContext`, `MustExec`, `MustExecContext`,
  `NamedExec`, `NamedExecContext`, `CopyFrom` and `SendBatch` on the
  transaction, unless the statement's leading constant starts with
  `SELECT`, `SET`, `SHOW` or `RESET`; and query methods whose leading
  constant starts with `INSERT`, `UPDATE`, `DELETE` or `MERGE`. The
  leading constant is the whole constant, the left operand of a `+`
  chain, or an `fmt.Sprintf` format, so a tenant or row-level security
  `SET LOCAL` built by concatenation is a read. A fully dynamic `Exec`
  query is a write.
- Success: a return when the function has no error result, or whose
  error is the nil literal or a local error variable not proven non-nil,
  on a path that deferred a Rollback. A path that proved any error
  non-nil is a failure path and is not checked for a missing Commit,
  even after `err = fmt.Errorf(..., err)`. A transaction without a
  deferred Rollback that is never completed belongs to
  `sql-transaction-not-completed`, so the two rules never report the
  same return. Functions in `_test.go` files, including testify suite
  methods, and functions that receive `*testing.T`, `*testing.B` or
  `testing.TB` are skipped.
- Failure after Commit: a return whose error is proven non-nil after
  the Commit, on a path that wrote and then committed without the
  Commit's error being proven non-nil. Before Commit the path records
  only whether it failed; after Commit it tracks each error variable.
  Recording a processing failure in the transaction, committing it and
  returning the processing error, or `fmt.Errorf` wrapping it, is not
  reported; `errors.New` and an `fmt.Errorf` that wraps an error proven
  after the Commit are.
- Commit shapes: `return tx.Commit()` ends the check; `err :=
  tx.Commit()` commits and follows `err`; `tx.Commit()`, `_ =
  tx.Commit()` and `defer tx.Commit()` drop the error and are reported;
  any other shape, such as `tx.Commit() != nil`, ends the check.
- Rollback: an explicit Rollback that is not deferred ends the check, so
  an intended rollback before a nil return is not reported. A deferred
  Rollback, or a deferred function literal that uses the transaction
  only to roll it back, does not.
- Ownership and helpers: the shared `objectObligationEffect` decides
  transfers and helper effects, with the effect summaries from
  `internal/analysis/parameter_effects.go`. Returning, storing, sending
  or capturing the transaction, passing it to a helper without a known
  summary, or a helper whose summary guarantees completion ends the
  check.

## Fixtures

`internal/rulecatalog/sql_transaction_not_committed_test.go` reports:
a deferred Rollback with no Commit before `return nil`; the old
documentation example returning the `Exec` error; pgx, pgxpool, sqlx
`Beginx` with a rollback-only deferred literal, sqlx `MustBegin` falling
off the end of a function without results, and writes through
`tx.Unsafe()` with a deferred `tx.Tx.Rollback()`; an error return after
`if err := tx.Commit(); err != nil`; a package sentinel after `err =
tx.Commit(ctx)`; a dropped, blank and deferred Commit; an `INSERT ...
RETURNING` through `QueryRow`; writes in a loop; a non-constant `Exec`
statement; pgx `CopyFrom`; a bare return of a named error result; a
reused commit error variable; one return reached with two commit
states; and composite literal errors after Commit.

Near misses, none reported: the canonical `defer tx.Rollback(); ...;
return tx.Commit()`; explicit Rollback on errors and Commit on success,
including an `err != nil && !errors.Is(...)` guard; a function without
an error result that logs and returns on failure; `pgx.BeginFunc` and
`pgx.BeginTxFunc`; a helper whose summary proves it commits, returned
and checked; a transaction returned, stored in a field, passed to an
unknown function, or deferred to one; a deferred literal that commits;
a failure path that wraps, replaces or bare-returns the error; a `SET
LOCAL` built with `+` and a `SELECT` built with `fmt.Sprintf`; a
committed failure record followed by the processing error; a
`testing.TB` helper; `switch err` with a `default` failure; a
transaction without a deferred Rollback;
a read-only transaction with `SET LOCAL`, a read helper and `SELECT`;
an early `return nil` before any write; an intended `return
tx.Rollback()`; a swallowed `sql.ErrNoRows`; `tx.Commit() != nil`; a
read transaction that commits and returns a not-found sentinel; a
qualified sentinel such as `sql.ErrNoRows` before Commit; a local
failure helper and `errors.Join` returns; a tuple-returning call; and
unproven errors after Commit; a committed failure record followed by
the wrapped processing error; and a method in a `_test.go` file.
Further positives are an `UPDATE` built with `+`, a `DELETE` built with
`fmt.Sprintf`, a wrapped error proven after the Commit and an
`errors.New` after it, a pgx `SendBatch`, `case nil: return err` in a
`switch err`, and an unchecked error returned from a switch on a
string. A further test bounds the path states and the
number of tracked error variables, shows that scoped swallowed errors no
longer exhaust the bound, and keeps a dropped Commit when the bound
trips, and
`internal/rules/sql_transaction_not_committed_test.go` covers a missing
context, a missing signature and a range error.

## Hit Run

Two capped runs, read-only, one module at a time: 10 modules in the
external application codebase, skipping two applications that are being
reworked, and 256 modules in the Go library workspace. In both runs 7
library modules exited early on type errors in their own test packages
from in-progress dependency upgrades, unrelated to the rule, and their
ill-typed packages were skipped; the other 259 completed.

The first run, before review, reported 9 findings in 4 library modules
and none in the monorepo. All 9 were false positives, from two causes:

- 5 findings returned a call building the failure: `return failure()`
  from a local function literal in a loop (4 returns in one function)
  and `return nil, errors.Join(readErr, ...)` after a failed read. The
  rule treated any error that was not proven non-nil as a possible
  success.
- 4 findings returned a qualified sentinel, such as `return
  pkg.ErrAccessDenied` or `return pkg.ErrCheckpointCorrupt`. The rule
  recognized only unqualified package variables as non-nil.

Both were fixed: only the nil literal or a local error variable counts
as success, and qualified package-level error variables are proven
non-nil. Review then found further false-positive shapes that the
corpora did not contain: a failure path that reassigns or wraps its
error, `SET` and `SELECT` statements built by concatenation or
`fmt.Sprintf`, a committed failure record followed by the processing
error, test helpers, and `switch err` cases. Each has a fixture and a
fix, described in the contract above.

The second run, with every fix, reported no findings in either corpus.
The 9 sites from the first run are clean. No real defect was found:
every write function in both corpora commits on its successful paths.

## Preset

`correctness`. The final run has no findings, so the rule is
not noisy, and each reported shape is a real defect: writes lost on a
successful return, a committed change reported as failed, or a Commit
failure that discards every write unnoticed.

## Compatibility

A new rule in the default `correctness` preset can add findings to code
that passed before, in a minor release. The fix is to commit before
returning success, roll back explicitly when discarding the writes is
intended, or finish fallible work before Commit.

## Known Limitations

The rule metadata lists them: writes through helpers, prepared
statements, `sqlx.NamedExec(tx, ...)` and `WITH ... INSERT` through
query methods are not seen, while `LOCK`, `DECLARE` and `EXPLAIN`
through `Exec` count as writes and a leading SQL comment hides the
keyword; a missing Commit needs a deferred Rollback on the path;
functions without an error result must roll back explicitly on failure
returns; helper completions end the check whether they commit or roll
back; calls returned as the error are not treated as success; type
switches on the error prove nothing; deferred literals that do more
than roll back end the check; path states are bounded and keep only
dropped Commit findings when the bound trips; and the opt-in
`discarded-error` and `blank-error-discard` rules also report a dropped
Commit.
