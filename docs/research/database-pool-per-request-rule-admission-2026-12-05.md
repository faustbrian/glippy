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

Constructors come from one table in
`internal/rules/database_lifecycle.go`, which `database-pool-cap-unset`,
`database-pool-per-request` and `database-pool-per-call` all read.

`sqlx.NewDb` wraps a pool the caller already opened, so it is never
reported; an `sql.OpenDB` nested in its argument still is.

The loop shape requires four things: the result is a variable declared
in the loop body by `:=`, `=` or `var`, or `_`, or the call is a bare
statement; the variable is closed in the same loop body; it does not
escape the loop body; and
no constructor argument references a variable that the loop declares or
assigns, or contains a call other than a conversion, `len` or `cap`.

The pool escapes when it is returned, itself or as a method value such
as `pool.Close`, sent, stored into a field, map,
slice, composite literal or any other variable, passed to a goroutine,
captured by a stored or returned literal, or passed to a call that may
keep it. A call may keep it unless the callee's parameter summary,
from glippy's effect facts, proves a plain borrow, a later unconditional
top-level `Close` with no return, `break`,
`continue` or `goto` in between ends the pool anyway, or
the scope defers the pool's `Close`. Interface methods, function values
and library calls without a summary, such as `atomic.Pointer.Store`,
`append` or `registry.Register`, therefore count as keeping it.
Context arguments are ignored. That keeps a pool per tenant or per DSN, a
DSN read from `picker.Next()`, a retry loop that closes failed attempts
and returns or keeps the first successful pool, and pools collected into
a slice out of the rule.

In a handler, a constructor whose result is assigned to a field or a
package variable, or to a local that escapes the handler body by the
rule above, and a constructor in a literal passed to `sync.Once.Do`,
`sync.OnceFunc`, `sync.OnceValue` or `sync.OnceValues`, including the
forms with explicit type arguments, is lazy process-wide initialization
and is not reported. A loop inside a
non-handler literal nested in a handler reports once, from the literal's
own pass, rather than from both passes.

Dedicated connections from `pgx.Connect` and `pgx.ConnectConfig` are
not reported, because a per-subscriber `LISTEN` connection is
deliberate. They remain in `database-pool-per-call`.

## Fixture

`internal/rulecatalog/database_pool_per_call_test.go` uses a stub pgx v5
module. Positives cover `pgxpool.New` in a handler, `sql.Open` in a
goroutine literal and `pgxpool.New` in a nested handler literal inside a
handler, a bare-statement constructor, a `var` declaration and the
same-DSN open and close per iteration in a `range` loop, a discarded
`sql.Open` in a `for` loop, `NewWithConfig` in an `http.HandlerFunc`
literal, arguments built from a conversion, `len` and
`context.Background()`, constructors in literals passed to
`WaitGroup.Go` or a local function value, an index-expression target in
a handler, a pool in a handler that is only borrowed by a helper, an
`sql.OpenDB` nested in `sqlx.NewDb`, and a loop in a nested literal
reported exactly once. Near
misses cover a pool per tenant, a retry loop that keeps the first
success, a retry loop that closes a failed attempt and returns the
pool, a retry loop that closes a failed attempt and keeps the pool in
an outer variable, reconnect loops that keep the pool through
`atomic.Pointer.Store`, a setter, an interface `Register` or a `go`
statement, reconnect loops that `break` after keeping a repository
built from the pool or after a successful `Register` and close the
pool only on the path that falls through, a DSN the loop reassigns, arguments that call
`picker.Next()` or `fmt.Sprint`, pools kept in a slice or an outer
variable, a field target in a loop, lazy initialization through
`once.Do`, `sync.OnceValue`, `sync.OnceValue[*sql.DB]`,
`sync.OnceValues[*sql.DB, error]`, a field, a package variable and a
local later stored into a field in a handler, `sqlx.NewDb` in a handler, `pgx.Connect` in a handler, a startup function, a constructor
in a loop header, and a function that takes only an
`http.ResponseWriter`.

## False-Positive Boundary

An embedded `database/sql` driver such as SQLite opens files rather than
network connections, so a pool per request costs less there; such calls
still report. Message and RPC handlers with other signatures, and
constructors reached through helpers, are false negatives.

## Hit Run

A read-only run with this rule and `database-pool-per-call` enabled covered
every module in the private application monorepo at `ae64a43e27` and every
`~/Developer/golib` `go-*` module, with six modules unloadable as in earlier
runs. This rule reported no findings, and a rerun after the escape,
lazy-initialization and varying-argument changes still reports none.

## Preset

`suspicious`. The shape is almost always a defect, and the narrowed loop
form leaves out the legitimate per-tenant and retry loops.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release. The strict
and pedantic profiles now include it.

## Cost

One walk of each function body with the enclosing-node stack, plus a
few walks of the enclosing loop or handler body per constructor found.
The escape check reads glippy's parameter effect facts, so the rule
needs `RequiresEffectFacts`; the facts are shared with the other
lifecycle rules. No CFG search or SSA.

## Revisit Triggers

Recognize common message-handler signatures if dogfood shows per-message
pools.
