# `check-then-insert-race` Rule Admission, 2026-12-05

## Decision

Admit `check-then-insert-race` to the opt-in `suspicious` preset at
warning severity. The rule reports an `INSERT INTO` a table, without an
`ON CONFLICT` clause, that runs only when an earlier `SELECT` from the
same table in the same function returned `pgx.ErrNoRows` or
`sql.ErrNoRows`. pgx v5 is the primary target, with `pgx.ErrNoRows` as
the main signal, and `database/sql` is covered the same way. Generated
files and ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

Under Postgres's default READ COMMITTED isolation, two transactions
that look for the same missing row both see nothing, because neither
can see the other's uncommitted insert. Both then insert. With a unique
constraint the second caller gets an unexpected unique-violation error;
without one, the table now holds a duplicate booking, charge or
idempotency record. The Postgres documentation on transaction isolation
describes this anomaly and recommends `INSERT ... ON CONFLICT` for
insert-if-absent. A serializable transaction, an advisory lock or a
table lock also prevents it.

No standard analyzer, Staticcheck check or golangci-lint linter reports
this.

## Contract

Query text comes from the shared `querySources` reader in
`internal/rules/query_source.go`: the constant query argument of a pgx
v5 or `database/sql` call, or of a wrapper or interface method shaped
like one, including named constants such as sqlc-generated queries. Each
text is scanned with `internal/sqlscan` from DEVELOP-6629, so comments,
string literals and dollar-quoted bodies never match. A lookup is a
statement whose top level is a `SELECT`, and its table is the leading
name of its `FROM` clause. An insert is a statement whose top level is
an `INSERT`, including `WITH ... INSERT` and `INSERT ... SELECT`, with
no `ON CONFLICT` clause; its table is the scanner's write target. Names
compare as the scanner normalizes them, so a quoted `"Bookings"` is not
`bookings`, and an unqualified name matches any schema.

The insert is conditional on the lookup when it sits in the body of an
`if` whose condition mentions `ErrNoRows`, or after an `if` in the same
block that returns when the error is not `ErrNoRows`. A function is
skipped when it mentions `pgx.Serializable` or `sql.LevelSerializable`,
or when one of its queries calls a `pg_advisory` function, names the
`SERIALIZABLE` isolation level or runs `LOCK TABLE`.

## Fixture

`internal/rulecatalog/check_then_insert_race_test.go` uses a stub pgx v5
module. Positives cover a pgx lookup and insert through sqlc-style
constants, a `database/sql` lookup with a schema-qualified table and a
trailing comment, an inverted guard that returns unless the error is
`ErrNoRows`, and lookups whose text has a quoted identifier, a block
comment and escaped quotes, a `WITH ... INSERT`, an `INSERT ... SELECT`,
and an `ON CONFLICT` that appears only in a trailing comment. Near misses cover `ON CONFLICT`, an insert
into another table, an advisory lock, a serializable isolation level,
an unconditional insert, an insert before the lookup, dynamic SQL, an
insert inside a function literal, an insert only on the found path,
`ON CONFLICT` inside a string literal, an insert in another schema, an
`UPDATE` in the guard, an insert made by a helper, an insert into a
quoted `"Bookings"`, a lookup from a subquery, and an empty query.

## False-Positive Boundary

A function whose caller already runs it in a serializable transaction or
under a lock reports, because the rule only sees the function's own
body. A suppression or `ON CONFLICT` resolves it. Inserts made by
helpers, guards written as `switch` cases, and checks for an empty scan
are false negatives.

## Hit Run

A read-only run with only this rule enabled covered every module under
`~/Developer/mono/apps` at `ae64a43e27` and every `~/Developer/golib`
`go-*` module, with six modules unloadable as in earlier runs. The
first version, which only recognized inserts inside the `ErrNoRows`
branch, reported nothing; mono writes this pattern with an inverted
guard instead, which the contract now covers. The final run reports one
finding:

| Location | Classification |
| --- | --- |
| `location/internal/location/infrastructure/locationmutation/postgres_store.go:843` | False positive by contract. Both callers run `persistVersionWithHash` inside `runSerializable` after a `FOR UPDATE` lock on the owning row, and `application.service_points` has `UNIQUE (identity_id, content_hash)`. The serialization lives in the caller, which the rule cannot see. |

Forex's `publication_store.go` has the same lookup-then-insert shape, but
it takes an advisory lock first and inserts through a helper, so it is
correctly not reported.

## Preset

`suspicious`, because the reported shape is probably wrong even where
the corpus hit is safe today. An `INSERT` without `ON CONFLICT` that runs
after a no-rows `SELECT` is race-free only while every caller serializes
the work. That guarantee lives outside the function, is not visible at
the call site, and breaks silently when a new caller, a retry or a
redelivered message reaches the function without the lock or
serializable transaction. The one corpus hit, location's
`persistVersionWithHash`, is safe only because both of its current
callers use `runSerializable` with a `FOR UPDATE` lock. The fix is cheap
and local: `INSERT ... ON CONFLICT DO NOTHING` with a `RETURNING` or a
follow-up `SELECT` makes the function correct whoever calls it, and the
table already has the unique constraint that `ON CONFLICT` needs. A
suppression documents a deliberate reliance on the caller.

## Compatibility

A new rule in an opt-in preset. It ships in a minor release.

## Cost

Two walks of each function body and one `internal/sqlscan` pass over
each constant query argument. No CFG search or SSA.

## Revisit Triggers

Follow helpers that perform the insert, and recognize a serializable
transaction begun by the caller, if dogfood shows missed races or
caller-serialized noise.
