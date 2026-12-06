# Network Call In Transaction Rule Admission, 2026-12-05

## Problem

A database transaction holds its pooled connection and every row lock it has
taken until Commit or Rollback. An HTTP, gRPC or raw network call made while it
is open holds them for the remote side's whole latency. Under load the pool
runs dry and other work waits on the locked rows. If the call succeeds and the
transaction then rolls back, the remote side has acted on state that never
existed. Our services use pgx with HTTP clients to carriers and other
services, so the pattern is easy to write. This is DEVELOP-6602 under
DEVELOP-6600, the scaling and long-term stability rule gaps.

## Existing Coverage

`lifecycle/lock-across-call` and `lock-held-across-blocking-call` follow
mutexes, not transactions. `messaging/outbox-only` reports broker publishes
outside the transactional outbox, not calls inside a transaction.
`sql-transaction-not-completed` and `sql-transaction-used-after-completion`
track database/sql transaction state through the control-flow graph; this rule
reuses their acquisition-guard matching, the shared state-transition engine
and their helper completion effects, and extends the transaction types to
pgx and sqlx.

## Contract

The rule `network-call-in-transaction` tracks a transaction in two ways:

- Begun in the function: a call that `databaseBeginCall`, the helper the
  transaction lifecycle rules share, recognizes, assigned to a named
  variable and followed directly by a returning `err != nil` guard. That is
  any function or method whose name starts with begin, in any letter case,
  and that returns `(pgx.Tx, error)`, which covers `pgxpool.Pool.Begin`,
  `pgx.Conn.Begin` and `BeginTx` and project wrappers; database/sql
  `DB.Begin`, `DB.BeginTx` and `Conn.BeginTx`; and sqlx `Beginx` and
  `BeginTxx` on `DB` and `Conn`. Wrappers returning `(*sql.Tx, error)` or
  `(*sqlx.Tx, error)` are not followed (DEVELOP-6650), and sqlx
  `MustBegin` and `MustBeginTx` transactions are not tracked. The
  transaction lifecycle rules use the same matcher and, since DEVELOP-6718,
  follow sqlx transactions too. On an `*sqlx.Tx`, `tx.Tx` and
  `tx.Unsafe()` are the same transaction as `tx`: this rule counts
  `tx.Tx.Commit()` and `tx.Tx.Rollback()`, and a helper that receives
  `tx.Tx` and guarantees completion, as completing `tx`.
- Received as a parameter: a named parameter of a function or function literal
  whose type is a transaction. Its caller holds the transaction open while the
  function runs. This covers `pgx.BeginFunc` and `BeginTxFunc` callbacks and
  `go-postgres` `RunTransaction` callbacks, which receive `pgx.Tx`.

Transaction types are `pgx.Tx`, `*sql.Tx` and `*sqlx.Tx`. A `*pgxpool.Tx` is
not tracked: `pgxpool.Pool.Begin` returns `pgx.Tx`, so the concrete type is
rare, and its Commit is not mapped as a completion for helpers.

The rule reports a network call reached on any path where the transaction may
still be open. The finding points at the transaction as related information.
Network calls are:

- `net/http` `Get`, `Head`, `Post` and `PostForm`;
- `http.Client` `Do`, `Get`, `Head`, `Post` and `PostForm`, matched on the
  method's declared receiver, so a struct embedding `*http.Client` counts;
- any method named `Do` or `RoundTrip` with the signature
  `func(*http.Request) (*http.Response, error)`, which covers doer interfaces,
  `http.RoundTripper` and concrete transports;
- gRPC `ClientConn` `Invoke` and `NewStream`, and generated gRPC client
  methods, recognized by a trailing `...grpc.CallOption` parameter;
- `net.Dial`, `net.DialTimeout` and `net.Dialer` `Dial` and `DialContext`.

SDK, Redis and message broker clients are not sinks: their calls share no
shape the rule could recognize them by, and broker publishing belongs in the
transactional outbox, which `messaging/outbox-only` covers.

## Decisions

- Deferred completion. `defer tx.Rollback(ctx)` runs only when the function
  returns, so it does not close the transaction for calls after it. A direct
  Commit or Rollback, or a helper whose effect summary guarantees completion,
  closes it on that path. The flow joins paths with "may be open", so a
  Commit on only one branch still leaves the call reported. A helper's
  completion is read from its effect summary, which uses
  `rules.CompletesTransaction` for both database/sql `Commit` and `Rollback`
  with no arguments and pgx `Commit` and `Rollback` with a context, so
  `commit(ctx, tx)` and `finish(tx)` helpers close the transaction.
- Helpers. Calls inside project helpers are not followed. A helper that makes
  an HTTP request is reported only if it receives the transaction itself, in
  which case the call inside it is reported through the parameter. Following
  network effects through helpers would need a new effect kind and is left
  for later.
- Transaction parameters. Treating a received transaction as open is the only
  sound reading: nothing in the function can know the caller already
  committed, and passing a committed transaction around is itself a defect
  that `sql-transaction-used-after-completion` covers.
- Asynchronous work. Calls inside goroutines, deferred calls and nested
  function literals are not reported at the outer transaction, because they
  may run after it ends. A literal that takes a transaction parameter is
  checked on its own.
- Lost tracking. Reassigning the transaction variable or taking its address
  stops tracking it, so the rule stays quiet rather than guess.
- Test files are checked. A test that holds a transaction across a network
  call holds the same locks and connection, so its reports are true
  positives.
- Exemptions. There is no configuration to exempt adapters such as an outbox
  relay. The relay reads committed rows and calls out after its transaction,
  which the rule accepts; a reviewed exception takes a suppression with a
  reason.

## Sources

- PostgreSQL documentation on explicit locking: row locks are held until the
  transaction ends.
- pgx v5 and database/sql documentation: a transaction holds one connection
  from the pool until Commit or Rollback.
- The transactional outbox pattern, which our services use through
  `go-transactional-outbox` so that remote effects happen after commit.

## Fixture

`internal/rulecatalog/network_call_in_transaction_test.go` builds a module with
stub pgx v5, pgxpool, sqlx and gRPC packages.

Positives: `http.Client.Do` between `pool.Begin` and `tx.Commit` with a deferred
Rollback; `grpc.ClientConn.Invoke` inside a database/sql `BeginTx` transaction
before an explicit Rollback; a generated gRPC client method in a sqlx
`BeginTxx` transaction; `http.Get` in a function that receives `pgx.Tx`;
`net.Dial` after a Commit made on only one branch; and `http.Post` inside a
`pgx.BeginFunc` callback; and, against a pgx transaction parameter,
`http.DefaultClient.Do`, a doer interface's `Do`, `Do` through an embedded
`*http.Client`, a concrete transport's `RoundTrip`,
`http.DefaultTransport.RoundTrip`, `ClientConn.NewStream` and
`Dialer.DialContext`; `http.Get` in a loop body after a branch that rolls
back and continues; and `http.Get` after a pgx helper that commits on only
one path.

Near misses: a call after a pgx `commit(ctx, tx)` helper and after a
database/sql `finish(tx)` helper, a call after Commit, a call before Begin, a goroutine started after
Commit, a goroutine started while the transaction is open, a call in another
function the transaction never reaches, a lookalike `Do` method on a local
type, a blank `pgx.Tx` parameter, an unguarded `tx, _ := pool.Begin(ctx)`, and a
call after the transaction variable is reassigned.

## False-Positive Boundary

A reported call is made while the transaction may hold locks and a
connection, which is the defect even when the remote call is fast. The rule
can over-report only where a path it treats as open is in fact closed by
code it does not model, such as a wrapper method named differently from
Commit and Rollback without an effect summary. It can under-report through
helpers, wrappers that hide the transaction type, and asynchronous work.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth and including test files, found no reports. That
includes `go-identity/oauth/postgres`, whose transaction sites sit in a module
that also makes HTTP calls. About 630 non-test lines in the corpus name a
transaction type, mostly `go-postgres` and sqlc callbacks, and none of them
calls the network directly while the transaction is open; remote effects go
through the outbox. The rule is preventive.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/reference` loads with `GOWORK=off` and reports nothing. `go-identity/apikey/postgres` does not load; read by hand, its one
transaction, in an integration test, makes no network call while open.
`go-library-tools/release/compatibility-consumer` has a dependency that
fails to load and makes no network calls in a transaction. The flow runs only
in functions that hold a transaction and is bounded by the shared
state-transition change limit.

## Preset

The rule joins `performance`, with the performance and correctness
categories. The defect is pool exhaustion and lock contention under load, and
the `strict` and `pedantic` profiles enable `performance`.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on the control-flow tier and consumes effect facts for helper
completion. It skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `performance` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change.
