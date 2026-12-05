# `pgx-conn-not-released` Rule Admission, 2026-12-05

## Decision

Admit `pgx-conn-not-released` to the default `correctness` preset at
warning severity. The control-flow rule tracks a `*pgxpool.Conn` from a
direct `pgxpool.Pool.Acquire` call and reports when a normally returning
path reaches neither `Release` nor `Hijack` nor an ownership transfer.
Generated files and ill-typed packages are excluded, and no fix is
offered.

## Defect And Sources

The pgxpool documentation says `Acquire` returns a connection from the
pool and that `Release` must be called to return it; `Hijack` removes the
connection from the pool and hands the underlying `*pgx.Conn` to the
caller. An acquired connection that is never released stays checked out
for the life of the process. Each leak lowers the pool's effective size
by one, and once the pool reaches `MaxConns` every `Acquire`, `Query` and
`Begin` on it blocks until its context expires.

No standard or golangci-lint analyzer checks this. `sqlclosecheck`
handles rows and statements, not pooled connections. The compiler and
the default vet catalog accept the omission.

## Contract

Candidates are a single-call assignment or one-spec initialized `var`
declaration of a direct `Acquire` call on a `pgxpool.Pool` receiver
returning `*pgxpool.Conn`, followed optionally by a conventional
returning `err != nil` guard. `AcquireFunc` releases for the caller and
`AcquireAllIdle` returns a slice, so neither is a candidate. A direct or
deferred `Release` or `Hijack` discharges the obligation, as do
returning, storing or capturing the connection, returning the
`conn.Release` method value for the caller to run, a selected helper
whose summary guarantees `Release` or `Hijack`, and a helper outside the
selected modules. Parameter-effect summaries now treat `Release` and
`Hijack` on a `pgxpool.Conn` parameter as closing it, so a local helper
that releases is not reported as a borrow.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses the stub pgx v5 module.
Positives cover a connection never released, one released on only one
branch, and one passed to a selected helper that only borrows it. Near
misses cover `defer conn.Release()`, `Hijack`, a selected helper that
releases, returning the connection, returning `conn.Release` as a
cleanup function, a local function returning `*pgxpool.Conn`, and a
local type with an `Acquire` method.

## False-Positive Boundary

A connection stored in a field or captured by a closure transfers
ownership conservatively and is not followed further, which favors
missed leaks over noise. Release through an interface or a dynamic call
is likewise treated as a transfer.

## Hit Run

HITRUN_CONN

## Preset

`correctness`. HITRUN_CONN_PRESET

## Cost

One candidate pass and the shared obligation walk per `Acquire` call.
No SSA.

## Revisit Triggers

Track connections stored into an owning struct if dogfood shows leaks
through that shape.
