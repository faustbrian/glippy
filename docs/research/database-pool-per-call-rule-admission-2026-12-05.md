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

The result escapes, and is not reported, when it is returned, stored into
a field, map, slice, composite literal or channel, or captured by a
function literal that is returned or stored; a result assigned to a
package variable or a named result is not declared in the function and
is skipped too.

`internal/rulecatalog/database_pool_per_call_test.go` covers `pgxpool.New`
with a deferred `Close`, `pgx.Connect` and `sql.Open` closed before
return, a pool captured by a local function literal, and function
literals that open and close a pool, as positives. Near misses cover a
constructor that returns the pool, an open that closes only when `Ping`
fails and otherwise returns the pool, a Wire-style provider returning
the pool with a cleanup function, a named result, pools stored into a
field, a channel, a map, a composite literal and a stored closure, a
returned closure, a package-variable `Setup`, `init`, `main.main`, and a
test function.

## False-Positive Boundary

One-shot commands, load generators and probe scripts open a pool for
their single run inside a helper such as `run`, and that is correct.
They report, which is why the rule is opt-in.

## Hit Run

A read-only run covered every module under `~/Developer/mono/apps` at
`ae64a43e27` and every `~/Developer/golib` `go-*` module, with six
modules unloadable as in earlier runs. All seven findings are in `main`
packages of commands, examples and scripts, and all are intended:

| Location | Classification |
| --- | --- |
| `go-migrations/examples/job/main.go:34` | Intended. Example job's run function. |
| `go-scheduler/examples/distributed-singleton/main.go:185` | Intended. Example program. |
| `location/cmd/location-search-load-target/main.go:99` | Intended. Load-test target command. |
| `location/scripts/rolling-probe/main.go:110`, `:275` | Intended. Probe script. |
| `postal/cmd/postal-legacy-migrate/main.go:655` | Intended. One-shot migration command opening its target with `stdlib.OpenDB`. |
| `track/cmd/track-rpc-benchmark/main.go:161` | Intended. Benchmark command. |

Earlier versions also reported `forex-legacy-migrate`,
`location-rpc-load-target` and a third `rolling-probe` call, whose pools
escape to their callers; the escape check removes them. No serving path
opens a pool per call.

## Preset

`restriction`, per the opt-in policy for correct but noisy rules. The
narrow form, `database-pool-per-request`, is in `suspicious`.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release.

## Cost

One walk of each function body plus one body walk per constructor call
assigned to a variable. No CFG search or SSA.

## Revisit Triggers

Exclude whole `main` packages if users find the command-helper noise
outweighs the signal.
