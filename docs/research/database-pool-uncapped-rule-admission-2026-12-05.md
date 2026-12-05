# `database-pool-uncapped` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-uncapped` to the opt-in `restriction` preset at
warning severity. The rule reports `sql.Open` and `sql.OpenDB` results
that never receive `SetMaxOpenConns` in the opening function,
`pgxpool.NewWithConfig` calls whose configuration never has `MaxConns`
assigned in that function, and `pgxpool.New` calls whose connection
string is not a constant naming `pool_max_conns`. Test files, generated
files and ill-typed packages are excluded, and no fix is offered.

The ticket asked whether this should be a suspicious rule or a policy
rule with configuration. Neither fits as well as `restriction`: the
check needs no per-project values, and the hit run shows that most
production pools are capped in a different function than the one that
opens them, so a default-reachable preset would be mostly noise. Users
who want every pool capped where it is opened enable it.

## Defect And Sources

`database/sql` documents that `SetMaxOpenConns` defaults to zero,
meaning unlimited open connections. pgxpool documents that `MaxConns`
defaults to the larger of four and `runtime.NumCPU()`, and that the
connection string's `pool_max_conns` overrides it. Neither default is
tied to the server's `max_connections`. Several replicas that each grow
an unlimited `database/sql` pool, or several pgxpool processes on large
machines, exceed `max_connections` under load, and every further
connection attempt fails with "too many clients already".

## Contract

The cap must be visible in the function that opens the pool: a
`SetMaxOpenConns` call on the variable receiving the `database/sql`
pool, an assignment to `MaxConns` on a value rooted at the
configuration variable passed to `NewWithConfig`, or a constant
connection string containing `pool_max_conns`. A `database/sql` pool not
assigned to a local variable, for example one returned directly, is
reported because no cap call can be matched to it.

## Fixture

`internal/rulecatalog/pgx_pool_usage_test.go` covers `sql.Open` assigned
and returned directly, `pgxpool.New` with a variable connection string,
and `NewWithConfig` without `MaxConns` as positives. Near misses cover
`SetMaxOpenConns`, a constant connection string with `pool_max_conns`,
`config.MaxConns = 10`, unrelated calls, and a pool opened in a test
file.

## False-Positive Boundary

A pool capped by its caller or by a configuration builder in another
function reports, as does a connection string read from the environment
that carries `pool_max_conns`. Both are correct designs; the rule's
opt-in preset is the boundary that keeps them from reaching default
users.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module, with six modules unloadable as in earlier runs. Before
test files were excluded the run reported 124 findings, 116 of them in
tests that open a short-lived pool per test. Excluding test files
leaves eight:

| Location | Classification |
| --- | --- |
| `go-postgres/pool.go:107` | False positive by contract. `config.go` sets `MaxConns` (default 10) in the configuration builder before this call. |
| `go-lease/examples/postgres/main.go:17` | Intended. Example program with a single client. |
| `go-migrations/examples/job/main.go:34` | Intended. Example migration job. |
| `go-scheduler/examples/distributed-singleton/main.go:185` | Intended. Example program. |
| `location/cmd/location-migrate/main.go:90` | Intended. One-shot migration command with a single sequential user. |
| `location/scripts/rolling-probe/main.go:110`, `:275`, `:409` | Intended. Short-lived probe script. |

None is a defect in production serving paths, which build their pools
through capped configuration. That is the expected profile for a
restriction rule: it states a house style that some projects want
enforced everywhere.

## Preset

`restriction`, per the opt-in policy for correct but noisy rules.

## Compatibility

A new rule in an opt-in preset. It adds findings only for projects that
enable `restriction` and ships in a minor release.

## Cost

One walk of each function body, plus one further body walk per pool
constructor call. No CFG search or SSA.

## Revisit Triggers

Follow the configuration into a builder function in the same package if
users want a narrower, default-reachable form.
