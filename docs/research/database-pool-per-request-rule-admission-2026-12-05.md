# `database-pool-per-request` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-per-request` to the opt-in `suspicious` preset at
warning severity. The rule reports `sql.Open`, `sql.OpenDB`,
`pgxpool.New`, `pgxpool.NewWithConfig`, `pgx.Connect` and
`pgx.ConnectConfig` when the call sits inside a `for` or `range` loop
body, or inside a function or function literal that takes an
`http.ResponseWriter` and an `*http.Request`. It is the narrow,
low-noise form of the ticket's pool-per-call candidate; the broad form
is `database-pool-per-call` in `restriction`. Generated files and
ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

Each of these constructors opens new server connections, and the pool
constructors also start background health checks. `database/sql`
documents that the returned `DB` is safe for concurrent use and should
be opened once and shared; pgxpool documents the pool as the long-lived
object an application creates at startup. Opening one per loop iteration
or per request multiplies connections by the request rate, pays a TCP,
TLS and authentication handshake on every call, and under load takes
Postgres past `max_connections`, after which every connection attempt
fails.

No standard analyzer, Staticcheck check or golangci-lint linter reports
this.

## Contract And Fixture

`internal/rulecatalog/database_pool_per_call_test.go` uses a stub pgx v5
module. Positives cover `pgxpool.New` in a handler function, `pgx.Connect`
in a `range` loop, `sql.Open` in a `for` loop, and `NewWithConfig` in an
`http.HandlerFunc` literal. Near misses cover a startup function, a
constructor in a loop header rather than its body, a function that takes
only an `http.ResponseWriter`, and a constructor in a goroutine literal
inside a loop, which is checked against the literal's own body.

## False-Positive Boundary

A loop that retries opening a pool until it succeeds is deliberate and
reports; a suppression records it. Message and RPC handlers with other
signatures, and constructors reached through helpers, are false
negatives.

## Hit Run

A read-only run with this rule and `database-pool-per-call` enabled
covered every module under `~/Developer/mono/apps` at `ae64a43e27` and
every `~/Developer/golib` `go-*` module, with six modules unloadable as
in earlier runs. This rule reported no findings.

## Preset

`suspicious`. The shape is almost always a defect, but startup retry
loops exist, so it stays opt-in.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release.

## Cost

One walk of each function body with the enclosing-node stack. No CFG
search or SSA.

## Revisit Triggers

Recognize common message-handler signatures if dogfood shows per-message
pools.
