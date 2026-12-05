# `database-pool-per-call` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-per-call` to the opt-in `restriction` preset at
warning severity. The rule reports `sql.Open`, `sql.OpenDB`,
`pgxpool.New`, `pgxpool.NewWithConfig`, `pgx.Connect` and
`pgx.ConnectConfig` results assigned to a local variable that the same
function closes, directly or with `defer`, in any function other than
`main.main` and `init`. Test files, generated files and ill-typed
packages are excluded, and no fix is offered.

## Defect And Sources

A function that opens and closes a pool around its own work creates a
pool per call. When it runs per request or per job, it has the same
cost and connection-limit failure as `database-pool-per-request`
describes, but the loop or handler that drives it is in a caller the
rule cannot see. The `database/sql` and pgxpool documentation both
describe the pool as a long-lived, shared object.

## Contract And Fixture

`internal/rulecatalog/database_pool_per_call_test.go` covers `pgxpool.New`
with a deferred `Close`, `pgx.Connect` and `sql.Open` closed before
return, and function literals that open and close a pool, as positives.
Near misses cover a constructor that returns the pool, `init`,
`main.main`, and a test function.

## False-Positive Boundary

One-shot commands, load generators and probe scripts open a pool for
their single run inside a helper such as `run`, and that is correct.
They report, which is why the rule is opt-in.

## Hit Run

A read-only run covered every module under `~/Developer/mono/apps` at
`ae64a43e27` and every `~/Developer/golib` `go-*` module, with six
modules unloadable as in earlier runs. All nine findings are in `main`
packages of commands, examples and scripts, and all are intended:

| Location | Classification |
| --- | --- |
| `go-migrations/examples/job/main.go:34` | Intended. Example job's run function. |
| `go-scheduler/examples/distributed-singleton/main.go:185` | Intended. Example program. |
| `forex/cmd/forex-legacy-migrate/main.go:109` | Intended. One-shot migration command. |
| `location/cmd/location-rpc-load-target/main.go:125` | Intended. Load-test target command. |
| `location/cmd/location-search-load-target/main.go:99` | Intended. Load-test target command. |
| `location/scripts/rolling-probe/main.go:110`, `:275`, `:409` | Intended. Probe script. |
| `track/cmd/track-rpc-benchmark/main.go:161` | Intended. Benchmark command. |

No serving path opens a pool per call.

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
