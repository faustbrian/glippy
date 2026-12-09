# Never Failing Test Rule Admission, 2026-12-09

## Defect

A test that never calls `Error`, `Fatal` or `Fail`, directly or through a
helper, passes whatever the code under test returns:

```go
func TestCancellationPropagates(t *testing.T) {
	for failAt := 1; failAt <= 30; failAt++ {
		ctx := &stagedCancellation{failAt: failAt}
		_, _ = value.Mul(ctx, rate) // result and error both discarded
	}
}
```

It only shows that the code compiles and does not panic or hang. Coding
agents write such tests with names that promise a check the body never
makes, and mutation testing reports every mutant in the code they run as
surviving. PHPUnit marks them as risky and jest's `expect-expect` reports
them. This is candidate 1 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

The compiler, `go vet` and Staticcheck do not report it, and no Glippy rule
asks whether a test can fail.

## Contract

In `_test.go` files the rule reports a `Test` function with one
`*testing.T` parameter, at its name, when its body has no failure path. A
body, including the function literals in it, has one when it:

- calls `Error`, `Errorf`, `Fail`, `FailNow`, `Fatal` or `Fatalf` declared
  by the `testing` package, on any testing value or a type that embeds one;
- calls `panic`, `os.Exit`, `log.Fatal*` or `log.Panic*`, as functions or
  `*log.Logger` methods;
- passes a testing value, a `*testing.T`, `*testing.B`, `*testing.F` or
  `testing.TB` variable or field, anywhere other than as the receiver of a
  method call or as an argument to an in-package function whose declared
  parameter, before any instantiation, is a testing type and which has no
  failure path; this covers assertion
  libraries, helpers that take an interface of their own, mock controllers,
  structs and conversions;
- reads a variable or field of function type declared outside the body,
  such as a closure the parent test built and a subtest calls, or a
  package-level hook;
- reads a local variable declared outside the function, not one of its own
  parameters, whose type can reach a testing value through a pointer,
  interface, function, channel or map, such as an assertion object built
  with `assert.New(t)`, a suite or a harness that a subtest captures from
  its parent; a captured variable that holds only basic values, as most
  table cases do, is exempt;
- uses a failure method, `Run`, `Cleanup` or `Fuzz` as a method value; or
- passes a named function to `Run`, `Cleanup` or `Fuzz` that has a failure
  path, or any function value the rule cannot follow.

The rule follows in-package functions that receive a testing value and
named functions passed to `Run`, `Cleanup` and `Fuzz`. A method expression
such as `(*testing.T).FailNow(t)` is classified like the method call. A function without a
body, from another package, or already on the current chain of followed
calls counts as able to fail.

When a test can fail, each function literal it passes to `(*testing.T).Run`
is checked the same way and reported at `t.Run` when it cannot fail. A test
with no failure path is reported once, not again for its subtests.

The rule leaves alone a test whose first statement, after any
`t.Parallel()`, is a skip; `unconditionally-skipped-test` reports it.
`TempDir`, `Setenv`, `Chdir` and `ArtifactDir` fail only when the
environment does, so they do not count as a check.

A body that only declares and assigns to the blank identifier, with named
zero values for method values, gets the message that the compiler already
checks it, with the help to move the assertions to package level, when
nothing outside function literals can fail at run time: no call other than
a conversion, type assertion, channel receive, index, slice, dereference,
division, or selector through a pointer, such as a value method of a nil
pointer. Such a check panics at package level, so it keeps the general
message. Every other report
says the test passes unless the code panics.

## Near Misses

Each has a fixture: a test that calls `t.Errorf`; an in-package helper
that calls `t.Fatal`, directly and through another helper; an assertion
library in another package; `panic`, `os.Exit`, `log.Fatal` and
`log.Panicf`; `(*testing.T).FailNow(t)` as a method expression; a closure
that fails, called by the test or by a subtest; a harness a subtest
captures, directly, one field deeper, or through an index, a dereference
or an address; an assertion object from another package that a subtest
captures, directly, through an alias, or through a suite accessor; helpers
that take a named or an anonymous interface instead of a testing type, and
a generic helper constrained by one; a package-level hook and a function
field; a method value of `t.Errorf`; a testing value placed in a struct or
appended to a slice; a named subtest that fails; a subtest from another
package, from a function variable, and from a call's result; a named
cleanup that panics; a recursive helper; a conversion to `testing.TB`; `t`
passed to `fmt.Sprint`; a leading skip; `TestMain`, `Testable`, a two-
parameter `TestTwo`, a benchmark, a fuzz target, a helper, and a `Test`
function in a non-test file.

Positive fixtures cover discarded results; a compile-only body with a
generic instantiation and method values; bodies that assign a type
assertion, a channel receive, an index, a slice, a dereference, a
division, a field through a pointer or a value method of a nil pointer to
the blank identifier; an empty test; `t.Parallel` and `Helper` called as
method expressions; a test that only logs, calls `TempDir`, uses `t.Logf`
as a method value, passes `t` to a variadic `testing.TB` helper, formats a
package variable, sets a function field in a struct literal, reads a
testing field and runs a logging subtest; a goroutine race-only test and a
timeout-only test; a test whose only subtest is a named non-failing
function; local declarations and loops; and subtests that do not fail
beside one that does, including a compile-only subtest, a nested one, and
ones that only read a captured string, struct of strings, array of strings
or recursive struct.

## False-Positive Boundary

The claim, that no failure is reachable through the testing API, panics or
process exits, is exact apart from the functions the rule does not follow:
a test that relies on an in-package helper which panics on a mismatch, but
does not receive `t`, is reported. Correct tests are reported when their
oracle is outside the testing API: the race detector, a panic in the code
under test, or the test timeout. Compile-only tests are correct but belong
at package level.

## Preset

The rule joins the opt-in `restriction` preset with the suspicious and
maintainability categories. Its claim is always true, but most reports are
compile-only or smoke tests rather than defects, so it does not belong in a
curated preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the testing types and the in-package
functions it follows; it indexes the package's function declarations once
and shares the index between files. It skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. What a test should check is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 249 Golib modules, glippy included, and the ten
modules of the private application monorepo reports 45 tests, as the
survey's syntax prototype did, with no new false-positive class. Seven
Golib modules did not load because of unresolved local dependencies.

Of the 32 Golib reports:

- 3 are real defects, where the name promises a check that is missing:
  go-money's `TestCancellationPropagatesFromEveryBoundedArithmeticStage`
  discards every result and error, and go-queue's
  `TestRedisReclaimLoopReportsErrorsAndPreservesClaimedWorkOnStop` and
  `TestFetchTaskHandlesReadErrors` assert neither the reported errors nor
  the preserved work. They are filed as DEVELOP-7015 and DEVELOP-7016.
- 17 are compile-time contract tests. 15 get the compile-only message; two
  call a constructor or a generic signature check and get the general one.
  Before named zero values and function literals counted as compile-only,
  eight of go-rate-limit's API tests got the general message too.
- 9 are smoke tests that only show the code does not panic: two analyzer
  tests duplicated across glippy and go-analysis, coverage padding in
  go-json-schema, go-wsdl and go-circuit-breaker, and no-op receivers in
  go-kafka and go-retry.
- 3 rely on an oracle outside the testing API: a race-detector test in
  go-settings, a benchmark environment log in glippy, and a subtest in
  go-analysis that runs `main()`.

In the private application monorepo, 11 reports are compile-time contract
tests, all with the compile-only message, and 2 run a command's `main()`
as a smoke test.

## Compatibility

This is a new rule in the opt-in restriction preset. It does not change the
default preset or any existing rule, so it is a minor change.
