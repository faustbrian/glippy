# `database-pool-cap-unset` Rule Admission, 2026-12-05

## Decision

Admit `database-pool-cap-unset` to the opt-in `restriction` preset at
warning severity. The types-tier rule reports `sql.Open`, `sql.OpenDB`,
pgx's `stdlib.OpenDB` in v4 and v5, and sqlx's `Open`, `MustOpen`,
`Connect`, `ConnectContext` and `MustConnect` pool results that never
receive
`SetMaxOpenConns` in the opening function,
`pgxpool.NewWithConfig` calls whose configuration never has `MaxConns`
assigned in that function, and `pgxpool.New` calls whose connection
string is not a constant naming `pool_max_conns`. `sqlx.NewDb` wraps a
`*sql.DB` the caller already opened and is never reported; the wrapped
pool is the one that needs the cap, and an `sql.Open` or `sql.OpenDB`
in the same function still reports on its own. Test files, generated
files and ill-typed packages are excluded, and no fix is offered.

The ticket asked whether this should be a suspicious rule or a policy
rule with configuration. Neither fits as well as `restriction`: the
check needs no per-project values, and the hit run shows that most
production pools are capped in a different function than the one that
opens them, so a default-reachable preset would be mostly noise. Users
who want every pool capped where it is opened enable it.

## Defect And Sources

`database/sql` documents that `SetMaxOpenConns` defaults to zero,
meaning unlimited open connections, and pgx's `stdlib.OpenDB` and sqlx
return the same `*sql.DB`. pgxpool documents that `MaxConns` defaults to
the larger of four and `runtime.NumCPU()`, and that the connection
string's `pool_max_conns` overrides it. `NumCPU` counts the cores of the
node the process runs on, not the container's CPU quota, so the same
image opens far more connections on a 64-core node than on a 4-core one.
Neither default is tied to the database server's connection limit.
Several replicas that each grow an unlimited `database/sql` pool, or
several pgxpool processes on large nodes, exceed that limit under load,
and every further connection attempt fails.

## Contract

Constructors come from one table in `internal/rules/database_lifecycle.go`,
which this rule reads for its pool entries; single-connection entries
such as `pgx.Connect` are not pools and never report. The
cap must be visible in the function that opens the pool: a
`SetMaxOpenConns` call on the same identifier or field-selector path
that receives the `*sql.DB`, or on its embedded `DB` field for an
`sqlx.DB`, such as `s.db` after `s.db, err = sql.Open(...)` or
`db.DB.SetMaxOpenConns(10)`, an assignment to `MaxConns` on a value rooted at the
configuration variable passed to `NewWithConfig`, or a constant
connection string containing `pool_max_conns`. A `database/sql` pool not
assigned to a local variable, for example one returned directly, is
reported because no cap call can be matched to it.

## Fixture

`internal/rulecatalog/pgx_pool_usage_test.go` covers `sql.Open` assigned
and returned directly, `sql.OpenDB`, `stdlib.OpenDB`, `pgxpool.New` with
a variable connection string, `NewWithConfig` without `MaxConns`, each
sqlx constructor other than `NewDb`, and pgx v4's `pgxpool.Connect` and `stdlib.OpenDB` as
positives. Near misses cover `SetMaxOpenConns` on a local variable, on
a `var`-declared variable, on a field path, and on an sqlx pool directly
and through its embedded `db.DB`; pgx v4's `ConnectConfig` with
`MaxConns` and `Connect` with `pool_max_conns`; a dedicated
`pgx.Connect`; a constant connection string with `pool_max_conns`;
`config.MaxConns = 10`; `sqlx.NewDb` over a parameter and over
`s.raw`; unrelated calls; and a pool opened in a test file.

## False-Positive Boundary

A pool capped by its caller or by a configuration builder in another
function reports, as does a connection string read from the environment
that carries `pool_max_conns`. Both are correct designs; the rule's
opt-in preset is the boundary that keeps them from reaching default
users.

## Hit Run

A read-only run with only this rule enabled covered every module in the private
application monorepo at `ae64a43e27` and every `~/Developer/golib` `go-*`
module, with six modules unloadable as in earlier runs. Before test files were
excluded the run reported 124 findings, 116 of them in tests that open a
short-lived pool per test. Excluding test files left eight, and adding pgx's
`stdlib.OpenDB` to the constructor table added two more, for ten:

| Location | Classification |
| --- | --- |
| `go-postgres/pool.go:107` | False positive by contract. `config.go` sets `MaxConns` (default 10) in the configuration builder before this call. |
| `go-lease/examples/postgres/main.go:17` | Intended. Example program with a single client. |
| `go-migrations/examples/job/main.go:34` | Intended. Example migration job. |
| `go-scheduler/examples/distributed-singleton/main.go:185` | Intended. Example program. |
| `cmd/<migrate>/main.go:90` in application A | Intended. One-shot migration command with a single sequential user. |
| `scripts/rolling-probe/main.go:110`, `:275`, `:409` in application A | Intended. Short-lived probe script. |
| `cmd/<legacy-migrate>/main.go:655` in application B | Intended. One-shot migration command opening its target with `stdlib.OpenDB`. |
| `internal/bootstrap/migrate_command.go:291` in application B | Intended. Migration command composition opening one `*sql.DB` per run. |

A rerun after `sqlx.NewDb` was excluded reports the same ten; none of
them goes through `NewDb`.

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

A types-tier rule on function declarations and literals: one walk of
each function body, plus one further body walk per pool constructor
call. No CFG or SSA.

## Revisit Triggers

Follow the configuration into a builder function in the same package if
users want a narrower, default-reachable form.
