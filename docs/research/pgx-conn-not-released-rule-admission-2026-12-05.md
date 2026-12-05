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
declaration of any call returning `(*pgxpool.Conn, error)`, followed
optionally by a conventional returning `err != nil` guard. That covers
`pgxpool.Pool.Acquire`, methods promoted from an embedded pool, and
application wrappers around `Acquire`; a function with that result is
assumed to hand the caller a connection it must release. `AcquireFunc`
releases for the caller and `AcquireAllIdle` returns a slice, so
neither is a candidate. A direct or deferred `Release` or `Hijack` on
the connection variable discharges the obligation, as do returning,
storing or capturing the connection, returning the `conn.Release`
method value for the caller to run, a selected helper whose summary
guarantees `Release` or `Hijack`, and a helper outside the selected
modules. Parameter-effect summaries treat `Release` and `Hijack` on a
`pgxpool.Conn` parameter, or declared on an interface the parameter is
held as, as closing it, so a local helper that releases is not reported
as a borrow.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses the stub pgx v5 module.
Positives cover a connection never released, one released on only one
branch, and one passed to a selected helper that only borrows it. Near
Wrappers returning `(*pgxpool.Conn, error)` from a local function and a
local method are positives too. Near misses cover `defer conn.Release()`, `Hijack`, a selected helper that
releases, returning the connection, returning `conn.Release` as a
cleanup function, a helper that releases through a local interface, and
a local function returning `*pgxpool.Conn` without
an error, which looks the connection up rather than acquiring it.

## False-Positive Boundary

A connection stored in a field or captured by a closure transfers
ownership conservatively and is not followed further, which favors
missed leaks over noise. Release through an interface or a dynamic call
is likewise treated as a transfer.

## Hit Run

A read-only run with this rule and `pgx-rows-not-closed` enabled covered
every module under `~/Developer/mono/apps` at `ae64a43e27` and every
`~/Developer/golib` `go-*` module. Six modules in `go-scim`,
`go-passkey` and `go-identity` fail to load for unrelated dependency
reasons and were not analyzed.

The first runs reported two findings, both false positives, and the
contract above now handles both:

| Location | Classification |
| --- | --- |
| `checkout/internal/platform/runtimeschema/runtime.go:127` | Returns `connection.Release` as the caller's cleanup function. Returning the method value now transfers ownership. |
| `postal/internal/legacyimport/adapter/postgres/preflight.go:169` | Passes the connection to `acquireVerifiedConnection`, which releases it through a local `acquiredConnection` interface. Helper summaries now treat `Release` declared on an interface as releasing. |

The final run reports no findings. Mono and golib acquire pooled
connections in few places, and those release them.

## Preset

`correctness`. A connection leak shrinks the pool for the life of the process,
and the final hit run reports nothing across mono and golib. Mono's
policy sets `presets = []` and does not select this rule, so its gate is
unchanged until the policy opts in.

## Compatibility

This is a new rule in the default `correctness` preset, so it can add
findings to code that passed before and ships in a minor release, never
a patch. Code that reports adds `defer conn.Release()` after the acquire
guard, or suppresses a deliberate hand-off with
`//glippy:ignore pgx-conn-not-released`.

## Cost

One candidate pass and the shared obligation walk per `Acquire` call.
No SSA.

## Revisit Triggers

Track connections stored into an owning struct if dogfood shows leaks
through that shape.
