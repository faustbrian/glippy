# `check-then-insert-race` Rule Admission, 2026-12-05

## Decision

Admit `check-then-insert-race` to the opt-in `restriction` preset at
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

The lookup's error is the variable that receives its `Scan` result,
either in `err := q.QueryRow(...).Scan(...)` or through a row variable
scanned later, as in `row := q.QueryRow(...)` and `err := row.Scan(...)`.
The insert is conditional on that lookup when it sits in the body of an
`if` whose condition proves the same variable is `ErrNoRows`, through
`errors.Is(err, pgx.ErrNoRows)`, `err == sql.ErrNoRows` or one operand
of an `&&`, or after an `if` in the same block that returns whenever
that variable is not `ErrNoRows`, through `!errors.Is(...)`,
`err != ErrNoRows` or one operand of an `||`. A condition that only
mentions `ErrNoRows`, such as `!errors.Is(err, pgx.ErrNoRows)` guarding
the insert itself, does not count, and the variable must not be assigned
between the lookup and the guard. A lookup of the same table whose error
is discarded or is not the one tested does not count.

A function is skipped when it mentions `pgx.Serializable` or
`sql.LevelSerializable`, or when one of its queries calls a blocking
`pg_advisory` function, names the `SERIALIZABLE` isolation level or
starts a statement with `LOCK`, with or without `TABLE`. A `SELECT ...
FOR UPDATE` or `FOR NO KEY UPDATE` on another table, such as the parent
account row, takes an exclusive row lock that the second caller waits
for, so it also suppresses the insert. The same lock on the looked-up
table does not, because a missing row takes no lock, so that shape still
reports.

Some locks do not serialize and still report. `FOR SHARE` and
`FOR KEY SHARE` are shared locks that both callers hold at once, and
`SKIP LOCKED` skips a locked row instead of waiting. A
`pg_try_advisory` function returns false instead of waiting, so it only
serializes when the caller scans its result and returns on false, which
the rule does not follow; it is treated as no lock.

Existence checks written as `SELECT EXISTS (...)` or `SELECT count(*)`
are out of scope: they return a row either way, so no `ErrNoRows` guard
follows them, and the rule does not read their result.

## Fixture

`internal/rulecatalog/check_then_insert_race_test.go` uses a stub pgx v5
module. Positives cover a pgx lookup and insert through sqlc-style
constants, a `database/sql` lookup with a schema-qualified table and a
trailing comment, an inverted guard that returns unless the error is
`ErrNoRows`, a lookup scanned through a row variable with an `&&`
guard, an `||` return guard, a `FOR UPDATE` on the looked-up table
itself, a `pg_try_advisory` lock whose result is discarded, a
`FOR SHARE` lock and a `FOR UPDATE SKIP LOCKED` lock on a parent table, and lookups whose text has a quoted identifier, a block
comment and escaped quotes, a `WITH ... INSERT`, an `INSERT ... SELECT`,
and an `ON CONFLICT` that appears only in a trailing comment. Near misses cover `ON CONFLICT`, an insert
into another table, an advisory lock, a serializable isolation level,
an unconditional insert, an insert before the lookup, dynamic SQL, an
insert inside a function literal, an insert only on the found path,
`ON CONFLICT` inside a string literal, an insert in another schema, an
`UPDATE` in the guard, an insert made by a helper, an insert into a
quoted `"Bookings"`, a lookup from a subquery, an empty query, a
negated `!errors.Is` or `!=` condition guarding the insert, a
`count(*)` lookup of the inserted table followed by a guard on another
lookup's error, an error reassigned by another lookup before the guard,
an earlier lookup of the same table whose error is discarded, a `LOCK`
statement without `TABLE`, and `FOR UPDATE` and `FOR NO KEY UPDATE`
locks on a parent table.

## False-Positive Boundary

A function whose caller already runs it in a serializable transaction or
under a lock reports, because the rule only sees the function's own
body. This includes a function literal passed to `pgx.BeginTxFunc`
with a serializable `TxOptions`: the options sit in the enclosing call,
outside the literal's body, so the literal reports. A suppression or `ON CONFLICT` resolves it. Inserts made by
helpers, guards written as `switch` cases, and checks for an empty scan
are false negatives.

## Hit Run

A read-only run with only this rule enabled covered all 10 modules
under `~/Developer/mono/apps` at `ae64a43e27` and all 92
`~/Developer/golib` `go-*` modules, and every module loaded. The
first version, which only recognized inserts inside the `ErrNoRows`
branch, reported nothing; mono writes this pattern with an inverted
guard instead, which the contract now covers. The final run, after the
guard was tied to the lookup's own error, reports the same single
finding: its guard returns unless that lookup's `err` is `ErrNoRows`,
and `err` is only reassigned after the guard.

| Location | Classification |
| --- | --- |
| `location/internal/location/infrastructure/locationmutation/postgres_store.go:843` | False positive by contract. Both callers run `persistVersionWithHash` inside `runSerializable` after a `FOR UPDATE` lock on the owning row, and `application.service_points` has `UNIQUE (identity_id, content_hash)`. The serialization lives in the caller, which the rule cannot see. |

Forex's `publication_store.go` has the same lookup-then-insert shape, but
it takes an advisory lock first and inserts through a helper, so it is
correctly not reported.

## Preset

`restriction`. An `INSERT` without `ON CONFLICT` after a no-rows `SELECT`
is race-free only while every caller serializes the work, so the shape
is worth flagging for teams that want insert-if-absent written with
`ON CONFLICT` everywhere. But the rule cannot see a caller's
serializable transaction or lock, and its only corpus hit, location's
`persistVersionWithHash`, is exactly that case: safe because both
callers use `runSerializable` with a `FOR UPDATE` lock. The record
therefore cannot show that every report is a real defect, which a
default-reachable preset requires, so the rule is opt-in. The fix it
asks for is cheap and local: `INSERT ... ON CONFLICT DO NOTHING` with a
`RETURNING` or a follow-up `SELECT`.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable that preset and ships in a minor release.

## Cost

Two walks of each function body and one `internal/sqlscan` pass over
each constant query argument. No CFG search or SSA.

## Revisit Triggers

Follow helpers that perform the insert, and recognize a serializable
transaction begun by the caller, if dogfood shows missed races or
caller-serialized noise.
