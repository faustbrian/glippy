# `database-pool-per-call` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-per-call` to the opt-in `restriction` preset at
warning severity. The rule reports a constructor from the shared table
in `internal/rules/database_lifecycle.go`, pools and dedicated
connections alike (`sql.Open`, `sql.OpenDB`, pgx's `stdlib.OpenDB`,
sqlx, pgxpool v4 and v5, and `pgx.Connect` and `pgx.ConnectConfig` in v4
and v5), whose result is a variable declared in the function that the
same function closes, directly or with `defer`, and that does not
escape. `main.main`, `init`, test files, generated files and ill-typed
packages are excluded, and no fix is offered. The message says "pool"
for pool constructors and "connection" for dedicated connections.

## Defect And Sources

A function that opens and closes a pool around its own work creates a
pool per call. When it runs per request or per job, it has the same
cost and connection-limit failure as `database-pool-per-request`
describes, but the loop or handler that drives it is in a caller the
rule cannot see. The `database/sql` and pgxpool documentation both
describe the pool as a long-lived, shared object.

## Contract And Fixture

Constructors come from one table in
`internal/rules/database_lifecycle.go`, which `database-pool-cap-unset`,
`database-pool-per-request` and `database-pool-per-call` all read.

`sqlx.NewDb` wraps a pool the caller already opened and is never
reported.

The result escapes, and is not reported, when it is returned, itself or
as a method value such as `db.Close`, stored into
a field, map, slice, composite literal, channel or any other variable,
passed to a goroutine, passed as an argument to a call that may keep it,
or captured by a function literal that is returned or stored. A call
may keep the pool unless the callee's parameter summary, from glippy's
effect facts, proves a plain borrow, as for `countWith(ctx, db)`, or an
unconditional top-level `Close` with no return, `break`,
`continue` or `goto` in between follows the
call. Interface methods, function values and library calls without a
summary, such as `atomic.Pointer.Store`, `append` and `sqlx.NewDb`,
therefore count as keeping it, as does a same-package constructor such
as `newRepo(db)` whose summary records the hand-off. When the function
defers the pool's `Close`, directly or in a deferred literal, call
arguments other than a `go` statement's are not escapes, because
whatever wraps the pool holds a closed pool once the call returns. A result assigned to a package variable or a
named result is not declared in the function and is skipped too.

`internal/rulecatalog/database_pool_per_call_test.go` covers `pgxpool.New`
with a deferred `Close`, `pgx.Connect` and `sql.Open` closed before
return, a pool captured by a local function literal, function literals
that open and close a pool, a pool passed to helpers whose summaries
prove a borrow, a pool passed to an interface method and then closed
unconditionally, a pool wrapped by `newRepo` under a deferred `Close`, and `sqlx.MustOpen`, `sqlx.ConnectContext` and pgx v4
`stdlib.OpenDB` with deferred `Close`, as positives. Near misses cover a
constructor that returns the pool, an open that closes only when `Ping`
fails and otherwise returns the pool, a Wire-style provider returning
the pool with a cleanup function, a named result, pools stored into a
field, a channel, a map, a composite literal, a package variable and a
stored closure, pools passed to `newRepo` and returned, appended to a
registry, wrapped by `sqlx.NewDb` and returned, or wrapped by a helper
returning `(*Repo, error)`, a pool kept in an outer variable by a retry
loop (`keepFirst`), a pool kept through `atomic.Pointer.Store`, a
setter, an interface `Register` or a `go` statement, a pool passed to
an interface method followed by an early return before `Close`,
`sqlx.NewDb` in a handler, a pool whose `Close` method value is
returned beside a store built from it, a
returned closure, a package-variable `Setup`, `init`, `main.main`, and a
test function.

## False-Positive Boundary

One-shot commands, load generators and probe scripts open a pool for
their single run inside a helper such as `run`, and that is correct.
They report, which is why the rule is opt-in.

## Hit Run

A read-only run covered every module under the private application monorepo and
every `~/Developer/golib` `go-*` module, with six modules unloadable as in
earlier runs. All five findings are in `main` packages of commands, examples and
scripts, and all are intended:

| Location | Classification |
| --- | --- |
| `go-migrations/examples/job/main.go:34` | Intended. Example job's run function. |
| application A's `cmd/<app>-search-load-target/main.go:99` | Intended. Load-test target command. |
| application A's `scripts/rolling-probe/main.go:110`, `:275` | Intended. Probe script. |
| application B's `cmd/<app>-rpc-benchmark/main.go:161` | Intended. Benchmark command. |

Earlier versions also reported application C's `<app>-legacy-migrate`,
application A's `<app>-rpc-load-target` and a third `rolling-probe` call, and
before the call-argument escape `go-scheduler`'s `distributed-singleton` example
and application D's `<app>-legacy-migrate`. In all of them the pool escapes to
the caller, returned directly, through its `Close` method value, or inside a
store or composition built from it, and the escape check removes them. A rerun
after the parameter-summary escape check reports the same five findings. No
serving path opens a pool per call.

## Preset

`restriction`, per the opt-in policy for correct but noisy rules. The
narrow form, `database-pool-per-request`, is in `suspicious`.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release.

## Cost

One walk of each function body plus a few body walks per constructor
call assigned to a variable. The rule reads glippy's parameter effect
facts, so it needs `RequiresEffectFacts`; the facts are shared with the
other lifecycle rules. No CFG search or SSA.

## Revisit Triggers

Exclude whole `main` packages if users find the command-helper noise
outweighs the signal.
