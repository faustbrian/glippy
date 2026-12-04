# Goroutine Test Termination Rule Admission, 2026-12-04

## Defect

`FailNow`, `Fatal`, `Fatalf`, `SkipNow`, `Skip`, and `Skipf` stop the test by
calling `runtime.Goexit`, which ends only the calling goroutine. Called from a
goroutine the test started, they end that goroutine and leave the test
running with whatever state the failure was meant to stop:

```go
func (s *suite) run() {
	go func() {
		if err := work(); err != nil {
			s.t.Fatal(err) // ends this goroutine, not the test
		}
	}()
}
```

The `testing` documentation says these methods must be called from the
goroutine running the test. Staticcheck reports this as SA2002. This is part
of the Staticcheck catch-up for DEVELOP-6521.

## Existing Coverage

`testing-goroutine-call` wraps the go vet testinggoroutine analyzer. It only
looks at `go` statements inside function declarations that have a parameter
written as `*testing.T` or `*testing.B`, and only at calls of the form
`x.Fatal()` with `x` a variable. On Staticcheck's own SA2002 testdata, whose
three positives sit in a function without parameters, it reports nothing. It
also misses fuzz targets (`*testing.F`), helpers and suite methods, and
receivers such as `s.t`.

## Contract

For each `go` statement whose function is a function literal, a local
function value, or a function or method declared in the package, the rule
looks at the calls directly in that function's body. It reports the `go`
statement once for each of the six methods called there on `testing.common`,
the type that `testing.T`, `testing.B`, and `testing.F` embed. This is
Staticcheck's SA2002 algorithm on SSA.

To avoid two diagnostics for one mistake, the rule leaves out a call that
`testing-goroutine-call` already reports: a call whose receiver is a plain
variable, in a goroutine started inside a function declaration with a
`*testing.T` or `*testing.B` parameter, or outside any function declaration.
A bound method value such as `stop := t.SkipNow; go stop()` is still
reported there, because the vet analyzer does not follow it.

## Near Misses

These do not report, and each has a fixture: Staticcheck's `fn3` and `fn4`
negatives, `t.Error` in a goroutine, a non-testing type with a `Fatal`
method (pointer or value receiver), calls through `testing.TB`, a call in a
function literal nested inside the goroutine, `go t.Fatal()` itself, a
goroutine running a function from another package or a function parameter,
and every shape `testing-goroutine-call` reports in tests, benchmarks, and
package-level function literals.

## False-Positive Boundary

Every report is a static call to one of the six methods directly inside a
function started with `go`, which is the documented misuse. A helper whose
goroutine is always joined before the test ends still breaks the rule,
because `Goexit` ends the helper goroutine and not the test; the fix is to
send the failure back.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The misuse is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on SSA, which resolves closures, local function values, and
promoted methods to their static callee. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions. Calls after a call that never returns, such as a second
`Fatal`, are unreachable in SSA and are not reported again.

## Fix

No fix is offered. Moving the failure back to the test goroutine needs a
channel or a wait group that only the author can place.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself,
with this rule and `testing-goroutine-call` both enabled, reported nothing.
Six `go-*` modules did not load because their local dependencies are out of
step (`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the
three `go-scim` modules), so they were not checked. The rule guards against
a known misuse rather than an existing backlog.

Each function costs one pass over its SSA instructions, plus one pass over
the started function for each `go` statement. The focused benchmark is
`BenchmarkGoroutineTestTerminationPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset, the `default` or `recommended` profiles, or
`testing-goroutine-call`, so it is a minor change. The `strict` and
`pedantic` profiles now include it.
