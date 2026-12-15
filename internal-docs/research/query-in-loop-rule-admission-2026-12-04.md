# Query In Loop Rule Admission, 2026-12-04

## Defect

A database query inside a loop is one round trip per iteration:

```go
for _, id := range ids {
	row := db.QueryRowContext(ctx, "SELECT name FROM users WHERE id = $1", id)
	// scan row
}
```

This is the N+1 query pattern. Latency and database load grow with the input,
and a list that is short in tests can be long in production. One query over
the whole set, such as `WHERE id = ANY($1)`, a multi-row statement, `COPY`, or
a `pgx.Batch`, does the same work in one round trip. It ranks twelfth in the
[strict rules survey](strict-rules-survey-2026-12-03.md), from semgrep's
performance rules.

## Existing Coverage

The compiler, `go vet`, Staticcheck, and the application lint floor do not
look at queries in loops. Glippy's resource rules check that rows,
transactions, and statements are closed, not how often they are issued.

## Contract

The rule reports a direct method call, from the method name through the
closing parenthesis, inside the body of a `for` or `range` loop when:

- the method is `Query`, `QueryContext`, `QueryRow`, `QueryRowContext`,
  `Exec`, or `ExecContext` on `database/sql` `DB`, `Tx`, or `Stmt`, one of
  the `Context` variants on `database/sql` `Conn`, or `Query`, `QueryRow`, or
  `Exec` on pgx v5 `Conn` or `Tx` or pgxpool `Pool`, `Conn`, or `Tx`,
  including methods promoted through embedding; and
- the loop iterates over a set whose size is not statically small.

A loop counts as statically small when it ranges over a composite literal,
an array or pointer to an array, an integer constant, or a package-level
variable, or when it initializes a counter to an integer constant and
compares that counter with another integer constant at most 100 away. Worker
loops that range over a channel or have no condition are not reported;
polling loops with a condition, such as `for ctx.Err() == nil`, still are. A
query inside a function literal is reported only when the literal is called
where it appears, outside `go` and `defer` statements, because other literals
may run elsewhere. A nested loop that is itself reported owns its
queries, so each call is reported once; a query inside a statically small
loop nested in a reported loop is reported for the outer loop.

## Near Misses

These do not report, and each has a fixture: a single query over the set;
ranges over a composite literal, a package-level migration list, an array, a
pointer to an array, and an integer constant; constant counter loops in
either direction; a polling loop without a condition; ranges over a channel
and a ticker; queries in closures stored, started with `go`, or deferred in a
loop; queuing into a `pgx.Batch`; `Tx.Commit`; and look-alike `Exec` methods
on other types and `Rows.Scan`. Positive fixtures also cover queue drains
with `for len(q) > 0`, reverse loops from `len(ids) - 1`, ranges over a
run-time integer and a function iterator, immediately called literals, an
unbounded loop inside a constant counter loop, a counter loop with a bound
over 100, a condition-based polling loop, a loop inside a closure, embedded
`*sql.DB` receivers, and pgxpool `Conn` and `Tx`.

## False-Positive Boundary

Every report is a query issued once per iteration. Whether that is a problem
depends on the loop's size at run time, which the rule cannot see: offline
migrations, imports, and loops over a handful of tables or dependencies are
acceptable. That uncertainty is why the rule is admitted to the `nursery`
preset with the performance category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the receiver types and constants. It visits
`for` and `range` statements, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Batching changes the SQL, the result shape, and the error
handling.

## Frequency, Cost, And Dogfood

Over the external application codebase's applications and the reusable `go-*`
modules, the rule reports 20 production and 41 test sites. The survey's estimate
of 100 matched any query call by name; most application queries go through
wrappers the rule does not follow. Of the production sites, 15 are in legacy
import and migration tools for applications A, B and C, which run offline and
loop over imported records or short lists of tables and statements. Four write
one row per dependency in `go-sequencer`'s store and one row per replayed record
in `go-transactional-outbox`'s store, and one probes slug candidates one query
at a time in application B's source store. All are real instances of the
pattern, and none is a correctness defect, so none is filed.

Each loop costs one walk over its body, plus a constant check per nested
loop, with no extra package loading. The focused benchmark is
`BenchmarkQueryInLoopPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the nursery preset and does not change the
default preset or any existing rule, so it is a minor change.
