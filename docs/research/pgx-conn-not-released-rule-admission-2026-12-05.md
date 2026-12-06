# `pgx-conn-not-released` Rule Admission, 2026-12-05

## Decision

Admit `pgx-conn-not-released` to the default `correctness` preset at
warning severity, as a preventive rule: every report is a path on which
an acquired pool connection is still checked out when the function
returns normally, which is a leak by construction. The control-flow rule
tracks the `*pgxpool.Conn` returned by a method named `Acquire` declared
on `pgxpool.Pool`, including one promoted through an embedded pool, or
by a function in the same package whose every return passes on such an
`Acquire` result or `nil`. It reports when a normally returning path
reaches neither `Release` nor `Hijack` nor an ownership hand-off.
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
declaration of such an `Acquire` call or same-package wrapper. A
wrapper counts only when the acquired variable is used for nothing but
being returned and the wrapper returns no function, so a wrapper that
hands back `c.Release` or registers `t.Cleanup(conn.Release)` arranges
the release itself and is not a candidate source. Getters
that return a connection the caller does not own, such as a
`session.Conn()` method returning a stored connection, are not
candidates, and neither are wrappers in other packages, `AcquireFunc`,
which releases for the caller, or `AcquireAllIdle`, which returns a
slice.

These discharge the obligation on a path: a direct or deferred `Release`
or `Hijack` on the connection variable; the edge on which the acquire
error, unchanged since the call, is non-nil, whatever the guard's shape;
returning, storing or capturing the connection; returning the
`conn.Release` method value for the caller to run; a selected helper
whose summary guarantees the release; and a helper outside the selected
modules.

Helper summaries record a release as its own effect kind,
`ParameterEffectRelease`, which only this rule accepts, so the generic
`resource-not-closed` and `resource-used-after-close` rules are
unchanged. The kind is recorded for `Release` with the signature `func()`
and `Hijack` with the signature `func() *pgx.Conn`, when the method is
declared by pgxpool or on an interface that a pool connection is held
as. On a value whose type also has `Close`, `Release` is recorded
without ending the summary, so a later `Close` on the same path still
makes the summary guarantee closing for the generic rules.

## Fixture

`internal/rulecatalog/pgx_lifecycle_test.go` uses the stub pgx v5 module.
Positives cover a connection never released, one released on only one
branch, one passed to a selected helper that only borrows it, one from a
same-package wrapper around `Acquire`, and one from an `Acquire`
promoted through an embedded pool. Near misses cover `defer
conn.Release()`, `Hijack`, selected helpers that release or hijack, a
helper that releases through a local interface, a connection from a call
through a function value, returning the connection, returning
`conn.Release` as a cleanup function, a `session.Conn()` getter, a
function that only returns `nil`, an `Acquire` method on a type that is
not a pgxpool pool, a wrapper returning the connection with its
`Release` method value, a test helper that registers
`t.Cleanup(conn.Release)`, and a function returning `*pgxpool.Conn` without an
error.

## False-Positive Boundary

A connection stored in a field or captured by a closure transfers
ownership conservatively and is not followed further, which favors
missed leaks over noise. Release through an interface or a dynamic call
is likewise treated as a transfer.

## Hit Run

A read-only run with this rule and `pgx-rows-not-closed` enabled covered every
module in the private application monorepo at `ae64a43e27` and every
`~/Developer/golib` `go-*` module, with six modules unloadable as in earlier
runs. Earlier versions reported two false positives, which the contract now
handles: application A's `runtimeschema/runtime.go:127` returns
`connection.Release` as the caller's cleanup function, and application B's
`preflight.go:169` releases through a local `acquiredConnection` interface in a
helper. The final run reports no findings.

## Preset

`correctness`, as a preventive rule. Every possible report is a connection
checked out at a normal return, which is a leak by construction, and the hit run
produces no false positives. The private application monorepo's policy sets
`presets = []` and does not select this rule, so its gate is unchanged until the
policy opts in.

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
