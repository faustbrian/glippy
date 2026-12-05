# `database-pool-per-request` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-per-request` to the opt-in `suspicious` preset at
warning severity. The rule reports a pool constructor (`sql.Open`,
`sql.OpenDB`, pgx's `stdlib.OpenDB`, sqlx's `Open`, `Connect` and
`MustConnect`, and pgxpool's `New` and `NewWithConfig` in v4 and v5) in
two shapes: called in a function or function literal that takes an
`http.ResponseWriter` and an `*http.Request`, including literals nested
in such a handler, and called in a loop body that opens the same pool on
every iteration. It is the narrow, low-noise form of the ticket's
pool-per-call candidate; the broad form is `database-pool-per-call` in
`restriction`. Constructors come from the shared table in
`internal/rules/database_lifecycle.go`. Generated files and ill-typed
packages are excluded, and no fix is offered.

## Defect And Sources

Each pool constructor creates a pool that opens new server connections
and runs background health checks. `database/sql` documents that the
returned `DB` is safe for concurrent use and should be opened once and
shared; pgxpool documents the pool as the long-lived object an
application creates at startup. A pool per request multiplies
connections by the request rate and pays a TCP, TLS and authentication
handshake on every call, and a pool opened and closed on every loop
iteration does the same per iteration. Under load the database server's
connection limit is exceeded, after which every connection attempt
fails.

No standard analyzer, Staticcheck check or golangci-lint linter reports
this.

## Contract

The loop shape requires three things: the result is a variable declared
in the loop body, or `_`, or the call is a bare statement; the variable
is closed in the same loop body; and no constructor argument references
a variable that the loop declares or assigns. That keeps a pool per
tenant or per DSN, a retry loop that keeps the first successful pool,
and pools collected into a slice out of the rule.

Dedicated connections from `pgx.Connect` and `pgx.ConnectConfig` are
not reported, because a per-subscriber `LISTEN` connection is
deliberate. They remain in `database-pool-per-call`.

## Fixture

`internal/rulecatalog/database_pool_per_call_test.go` uses a stub pgx v5
module. Positives cover `pgxpool.New` in a handler, `sql.Open` in a
goroutine literal and `pgxpool.New` in a nested handler literal inside a
handler, a bare-statement constructor and the same-DSN open and close
per iteration in a `range` loop, a discarded `sql.Open` in a `for` loop,
and `NewWithConfig` in an `http.HandlerFunc` literal. Near misses cover a
pool per tenant, a retry loop that keeps the first success, a DSN the
loop reassigns, pools kept in a slice or an outer variable, a `var`
declaration and a field target in a loop, `pgx.Connect` in a handler, a
startup function, a constructor in a loop header, and a function that
takes only an `http.ResponseWriter`.

## False-Positive Boundary

An embedded `database/sql` driver such as SQLite opens files rather than
network connections, so a pool per request costs less there; such calls
still report. Message and RPC handlers with other signatures, and
constructors reached through helpers, are false negatives.

## Hit Run

A read-only run with this rule and `database-pool-per-call` enabled
covered every module under `~/Developer/mono/apps` at `ae64a43e27` and
every `~/Developer/golib` `go-*` module, with six modules unloadable as
in earlier runs. This rule reported no findings.

## Preset

`suspicious`. The shape is almost always a defect, and the narrowed loop
form leaves out the legitimate per-tenant and retry loops.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release. The strict
and pedantic profiles now include it.

## Cost

One walk of each function body with the enclosing-node stack, plus one
walk of the enclosing loop per constructor found inside a loop. No CFG
search or SSA.

## Revisit Triggers

Recognize common message-handler signatures if dogfood shows per-message
pools.
