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

`testing-goroutine-call` wraps the go vet testinggoroutine analyzer. It runs
only in packages that import `testing`. It looks at `go` statements inside
function declarations that have a parameter written as `*testing.T` or
`*testing.B`, and at `go` statements outside any function declaration, such
as in a package-level function literal. It reads the started function only
when it can resolve it from syntax, and reports only calls of the form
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

To avoid two diagnostics for one mistake, the rule leaves out exactly the
calls `testing-goroutine-call` reports. The go vet analyzer runs only in
packages that import `testing`, only looks at goroutines started inside a
function declaration with a parameter written as `*testing.T` or
`*testing.B` or outside any function declaration, only reads the started
function when it can resolve it from syntax (a function literal in the `go`
statement, an identifier whose syntax object is first assigned a function
literal, or a static call of a function declared in the package), and only
reports `x.Method()` with `x` a variable. The rule mirrors each of those
conditions. So `stop := fn; go stop(t)`, a function value assigned after its
declaration, a receiver such as `s.t`, and a bound method value such as
`stop := t.SkipNow; go stop()` are still reported inside tests. A combined
fixture runs both rules and checks that each mistake is reported once.

The rule depends on `testing-goroutine-call` being enabled for those calls;
every profile that includes this rule includes both.

## Known Gaps

- A goroutine started inside a function that a test starts with `go`, such
  as `go s.run()` where `run` starts its own goroutine, can be reported by
  both rules, because the vet analyzer also reads nested goroutines of the
  function it follows.
- Goroutines started in the body of a range-over-func loop were not
  checked until 2026-12-06. Since DEVELOP-6552 the SSA dispatch also runs
  rules on the loop's synthetic yield function, so they are reported, as
  Staticcheck reports them, and a range-over-func loop inside a test
  function is left to testing-goroutine-call like any other goroutine
  there.
- Functions of other packages are not followed. Staticcheck has no bodies
  for them either, and following them would make results depend on which
  packages share a run.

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

A read-only run over the external application codebase's Go modules, every
module under the local `go-*` checkouts, and Glippy itself, with this rule
and `testing-goroutine-call` both enabled, reported nothing. Six `go-*`
modules did not load because their local dependencies are out of step
(`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the three
`go-scim` modules), so they were not checked. The rule guards against a
known misuse rather than an existing backlog.

Each function costs one pass over its SSA instructions, plus one pass over
the started function for each `go` statement. The focused benchmark is
`BenchmarkGoroutineTestTerminationPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset, the `default` or `recommended` profiles, or
`testing-goroutine-call`, so it is a minor change. The `strict` and
`pedantic` profiles now include it.

## Testify Require In Goroutines (2026-12-12)

DEVELOP-6751 ports the defect subset of golangci-lint's testifylint. Its
`go-require` check reports testify `require` assertions in goroutines:
each calls `FailNow` when the assertion fails, so it stops only the
goroutine and the test runs on, the same defect as a direct `t.FailNow`.
The rule's call through the `TestingT` interface is not static, so the
existing check did not see it.

The rule now also reports, in every goroutine it follows, a static call
to an exported function of `github.com/stretchr/testify/require` other
than `New`, including a generic one, or to a method of
`require.Assertions`, including the ones a testify suite's `Require()`
returns, and testify's `assert.FailNow` and `FailNowf`, as functions or
as methods of `assert.Assertions`, which a suite promotes as
`s.FailNow()`, under the message key `goroutine-test-testify`. A go
statement that starts such a call directly, such as
`go require.NoError(t, err)`, is reported, and goroutines started with
`(*sync.WaitGroup).Go`, added in Go 1.25, are followed like go
statements. `testing-goroutine-call` does not know testify, so these calls
are reported even where that analyzer covers the goroutine. A testing
method called in a `WaitGroup.Go` function that is nested in a goroutine
the analyzer follows, directly or through a local function value, is
left to it, since it reads nested function literals, unless a testing
`Run` lies in between, where the analyzer stops. `subtest-stops-parent`
and `subtest-uses-parent-test` leave function literals passed to
`WaitGroup.Go` to this rule but still check its other arguments, so each
mistake is reported once. A `WaitGroup.Go` call in a declared function a
test starts with `go helper()` can still be reported by both rules. The help no
longer suggests switching to `assert`, which testifylint calls masking
the problem; it asks to assert in the test goroutine.

Deliberate differences from go-require: its check of functions with the
`http.HandlerFunc` signature is not ported, and calls in helpers the
goroutine calls and in nested function literals are not followed, as for
the rule's other calls.

Fixtures cover `require.NoError` in a goroutine started by a test and by
a helper taking `testing.TB`, which the analyzer does not scan, `require.New(t).NoError` in a test function, a generic
`require.Equalf`, a suite's `s.Require().NoError` and `s.FailNow`,
`assert.FailNow` and `FailNowf`, `go require.NoError(...)` and
`WaitGroup.Go`, a `t.Fatal` in `WaitGroup.Go` reported once at top level,
inside a go statement and inside a subtest, and leave
alone `assert.NoError` and `require.New` in a goroutine, a `require` call
in a nested function literal, a `Go` method of another type that runs its
function in place, and a `require` call in the test goroutine.

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, about 41 of whose test files import
testify's `require`, reports nothing with or without the extension.
