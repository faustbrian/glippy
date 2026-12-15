# Sleep In Test Rule Admission, 2026-12-04

## Defect

A test that sleeps to wait for something guesses how long it takes:

```go
go worker.Start()
time.Sleep(100 * time.Millisecond)
if !worker.Ready() {
	t.Fatal("worker not ready")
}
```

Too short a sleep fails when the machine is loaded, as in CI under the race
detector, and too long a sleep slows every run. Sleep-based tests are both
flaky and slow. [100 Go Mistakes #86](https://100go.co/#sleeping-in-unit-tests-86)
and semgrep's test hygiene rules flag it. This is rank 14 of the
[strict-rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, staticcheck, and the golangci-lint floor do not
report it. No Glippy rule does.

## Contract

In `_test.go` files the rule reports a call to `time.Sleep`, however `time`
is imported, at its source range, when the innermost function or function
literal around it has a parameter of type `*testing.T`, `*testing.F`, or
`testing.TB`, aliases included: a test, a subtest, a fuzz target, or a test
helper. The test itself is then waiting on wall-clock time.

It does not report:

- sleeps started by a `go` statement or made in function literals without a
  testing parameter, such as goroutines, HTTP handlers, and fakes, which
  simulate work rather than wait for it;
- sleeps in benchmarks, which usually model the measured work;
- sleeps inside a polling loop of the test function: a `for` loop with a
  condition, or any `for` or `range` loop whose body can leave it early with
  a `return`, an unlabelled `break` outside nested loops, switches, and
  selects, or a labelled `break`, `continue`, or `goto` to a label outside
  the body. A `continue` or `goto` to the loop's own label continues or
  restarts the loop and does not count. Whether the loop has a deadline is not
  checked, and a table loop that exits early hides its sleeps too;
- sleeps inside a function literal passed directly to `synctest.Test`, at
  any depth, because they advance the bubble's fake clock; and
- other waits, such as receiving from `time.After` or a ticker, calls
  through a function value such as `sleep := time.Sleep`, and look-alike
  `Sleep` methods of fake clocks.

## Near Misses

These do not report, and each has a fixture: a goroutine, an HTTP handler,
and a local closure that sleep; a fake clock's `Sleep` method; a `select`
on `time.After`; a `synctest.Test` bubble, including a subtest inside it; a
benchmark's setup and loop; a `go time.Sleep` statement; a function without
a testing parameter; a polling loop with a condition, an endless loop that
breaks, a counted loop that returns, and an inner polling loop that leaves
with `continue outer`; a sleep in a non-test file, even in a
function with a `*testing.T` parameter; a suppressed sleep; and a generated
file. Positive fixtures cover a test, a subtest, subtests and sleeps inside a
table loop and a counted loop without an exit, a table loop whose only
breaks leave a nested loop, a switch, or an inner labelled loop, a table
loop whose inner loop continues the outer loop's own label, a fuzz test and its target,
a `testing.TB` helper, a blank testing parameter, an aliased testing type, a
renamed `time` import, and a parenthesized `time.Sleep`.

## False-Positive Boundary

A report is a test that waits a fixed time. It is intended when the test
measures elapsed time, such as a monotonic clock check, or asserts that
something does not happen within a window, which has no event to wait for.
Both need a reasoned suppression, or a fake clock. A sleep in a helper that
only a `synctest` bubble calls, or in a bubble literal bound to a variable
first, is reported although it is fake time. An endless loop that paces a
helper process, as in the `TestHelperProcess` pattern, is reported too.

## Preset

The rule joins the `pedantic` preset with the maintainability and suspicious
categories. Most reports are slow or fragile tests, not defects, and some are
intended, so it does not belong in a curated correctness preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `time.Sleep`, `synctest.Test`, and testing
types. It walks each test file once, plus one walk to find `synctest`
bubbles, skips generated files and packages with type errors, supports Go
1.25 and later, where `testing/synctest.Test` exists, and honors ordinary
suppressions.

## Fix

No fix is offered. What the test should wait for is a test decision.

## Frequency, Cost, And Dogfood

The survey counted 258 `time.Sleep` sites in test files with `rg`. A read-only
run over the external application codebase's applications and the reusable `go-*`
modules first reported 82 test sites, 18 in the applications and 64 in the
modules. A sample of 12 found six polling loops with a deadline, so the rule now
skips sleeps inside polling loops, those with a condition or an early exit. The
rerun reports 30 sites, 4 in the applications and 26 in the modules. A sample of
nine of the 52 dropped sites were all polling loops with a deadline. Of the
sites the narrower exemption kept, one paces a stress loop that races a
limiter's reset and two pace a helper process's heartbeat, which needs a
suppression. Of the six fixed waits in the sample, two wait for a goroutine to
reach a state, the shape the rule targets: an application's RPC admission test
sleeps 1.5 seconds before releasing a queued call, and go-lease's hardening test
sleeps 30 milliseconds before reading a handle's state. Two measure elapsed time
or latency, one lets a one-nanosecond context deadline pass, and one asserts
that no extra subscription appears within a window. None is a confirmed defect,
because none is known to fail; each is a slow or fragile test, which is why the
rule is pedantic.

The rule walks each test file twice. The focused benchmark is
`BenchmarkSleepInTestPackageAnalysis`.

## Compatibility

This is a new rule in the pedantic preset and does not change the default
preset or any existing rule, so it is a minor change. The curated pedantic
profile, which enables `pedantic`, now includes it.
