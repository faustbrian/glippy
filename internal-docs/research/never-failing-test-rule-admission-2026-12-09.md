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
  by the `testing` package, on any testing value or a type that embeds one,
  as a method or a method expression such as `(*testing.T).FailNow(t)`;
- calls `panic`, `os.Exit`, `runtime.Goexit`, `log.Fatal*` or
  `log.Panic*`, as functions or `*log.Logger` methods;
- passes a testing value, a `*testing.T`, `*testing.B`, `*testing.F` or
  `testing.TB` variable or field, anywhere other than as the receiver of a
  method call or as an argument to an in-package function whose declared
  parameter, before any instantiation, is a testing type and which has no
  failure path; this covers assertion libraries, helpers that take an
  interface of their own, mock controllers, structs and conversions;
- calls a function value, such as a table field `c.check(...)`, a closure
  assigned to a variable, an alias or a method value, or calls a method of
  an interface other than the testing package's, since the analysis cannot
  see which function runs; a function literal called where it is written
  is walked with the body instead;
- reads a variable or field of function type declared outside the body,
  such as a package-level hook;
- uses a failure method, `Run`, `Cleanup` or `Fuzz` as a method value; or
- passes a named function to `Run`, `Cleanup` or `Fuzz` that has a failure
  path, or any function value the rule cannot follow.

The rule follows every function and method declared in a `_test.go` file
that the test calls, whatever it receives, so a test helper that panics on
a mismatch counts as a check. Functions in non-test files, the code under
test, are followed only when they receive a testing value. Named
functions passed to `Run`, `Cleanup` and `Fuzz` are followed. A function
without a body, from another package, or already on the current chain of
followed calls counts as able to fail.

A test that runs a subtest can fail when the subtest can, and the subtest
literal is part of the walked body. Three review rounds found that whether
a subtest fails through state it captures from its parent test, such as an
assertion object, a suite accessor or a harness reached through an alias,
cannot be decided reliably by following each shape. Since DEVELOP-7029
the rule reports a subtest on its own, in a test that can fail, by the
opposite test: a function literal passed to `Run` that has no failure path,
calls no function declared in a `_test.go` file, which may read state the
test set up, and only reads, without assigning to, incrementing or taking
the address of, explicitly or by calling a pointer method on it or slicing
it as an array, variables declared outside it whose types are plain
values: numbers, booleans, strings, and arrays and structs of them.
Package variables count like local ones. A subtest that uses anything
else, a testing value, an interface, a function, a pointer, slice, map or
channel, or a struct holding one, is not reported, because it may fail
through it or hand a result back to the parent test, which may check it.
Of nested reportable subtests only the outermost is reported, at its
`func` keyword. Subtests that start with an unconditional skip are not
reported, and neither are the subtests inside them;
`unconditionally-skipped-test` checks only `Test` functions. Code outside
the test files that stores a testing value in its own package state is
not seen.

The rule leaves alone a test whose first statement, after any
`t.Parallel()`, is a skip; `unconditionally-skipped-test` reports it.
`TempDir`, `Setenv`, `Chdir` and `ArtifactDir` fail only when the
environment does, so they do not count as a check.

A body that only declares and assigns to the blank identifier, with named
zero values for method values, gets the message that the compiler already
checks it, with the help to move the assertions to package level, when
nothing outside function literals can fail at run time: no call other than
a conversion, no conversion from a slice to an array or array pointer, and
no type assertion, channel receive, index, slice, dereference, division,
or selector through a pointer, such as a value method of a nil pointer.
Such a check panics at package level, so it keeps the general message.
Every other report says the test passes unless the code panics.

## Near Misses

Each has a fixture: a test that calls `t.Errorf`; an in-package helper
that calls `t.Fatal`, directly and through another helper; test helpers
that panic, call `log.Fatal` or are methods of a test type, without
receiving `t`; an assertion library in another package; `panic`,
`os.Exit`, `runtime.Goexit`, `log.Fatal` and `log.Panicf`;
`(*testing.T).FailNow(t)` as a method expression; a closure that fails;
helpers that take a named or an anonymous interface instead of a testing
type, and a generic helper constrained by one; a package-level hook and a
function field; a method value of `t.Errorf`; a table field, a `t.Logf`
method value assigned to a variable, and an interface method called; a
testing value placed in a struct or appended to a slice; a named subtest
that fails; a subtest from another package, from a function variable, and
from a call's result; a named cleanup that panics; a recursive helper; a
conversion to `testing.TB`; `t` passed to `fmt.Sprint`; a leading skip;
`TestMain`, `Testable`, a two-parameter `TestTwo`, a benchmark, a fuzz
target, a helper, and a `Test` function in a non-test file.

Positive fixtures cover discarded results; a compile-only body with a
generic instantiation and method values; bodies that assign a type
assertion, a channel receive, an index, a slice, a dereference, a
division, a field through a pointer, a value method of a nil pointer, or a
slice converted to an array or array pointer to the blank identifier; an
empty test; `t.Parallel` and `Helper` called as method expressions; a test
that only logs, calls `TempDir`, uses `t.Logf` as a method value, passes
`t` to a variadic `testing.TB` helper, formats a package variable, sets a
function field in a struct literal, reads a testing field and runs a
logging subtest; a goroutine race-only test and a timeout-only test; a
test whose only subtest is a named non-failing function; and local
declarations and loops. A test whose subtests include one that fails is
not reported as a test, whatever its other subtests do.

Subtest fixtures report a subtest that reads a plain struct, an int, a
plain package variable and an array, and compile-only and empty subtests
of a test that can fail. They leave alone subtests that use an assertion
object, a suite whose accessor builds one, an alias of the assertion
object, a harness one field deeper, through a method and through its
testing field, a closure, a method value, an interface, a struct with a
function field passed to a non-test function, a package variable holding
an assertion object, a test helper that reads one, a slice, a pointer and
a struct holding a slice; subtests that assign, increment, range-assign,
index-assign, take the address of or write through a dereference of an
outer variable; subtests that call a pointer method on an outer atomic
counter, take it as a method value or copy into a slice of an outer
array; a subtest that calls a method of a generic type declared in a test
file; subtests that assign to another package's plain variable or call a
pointer method on one; an external test's subtest that calls a helper from the package's
`export_test.go`, beside a reported external subtest; a subtest that uses the parent's `t` under another
parameter name; a subtest that fails itself; the subtest of a skipped
subtest; and a test that cannot fail, which is reported once as a test.

## False-Positive Boundary

The claim, that no failure is reachable through the testing API, panics or
process exits, holds for what the rule follows. Code under test is
followed only when it receives a testing value, so a test whose only
oracle is a panic in the code under test is reported, as are tests whose
oracle is the race detector, the test timeout, or a third-party logger's
`Fatal`. Those correct tests need a suppression with the reason.
Compile-only tests are correct but belong at package level.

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
modules of the external application codebase, at the reviewed head,
reports 44 tests, one fewer than the survey's syntax prototype, which also
reported one subtest, with no new false-positive class. Seven Golib
modules did not load because of unresolved local dependencies.

With subtest reporting (DEVELOP-7029), a run over 248 Golib modules and
nine private application modules reports the same 42 tests as the
current rule and no subtest. A diagnostic build that reported every
subtest without a failure path of its own, whatever it used from outside,
also reported none, so the rule cannot report a subtest there at all and
the outer-value check, which only removes reports, adds no false one. Seven go-identity and
go-passkey modules did not load because of in-progress work.

Of the 31 Golib reports:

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
- 2 rely on an oracle outside the testing API: a race-detector test in
  go-settings and a benchmark environment log in glippy.

In the external application codebase, 11 reports are compile-time contract
tests, all with the compile-only message, and 2 run a command's `main()`
as a smoke test.

## Compatibility

This is a new rule in the opt-in restriction preset. It does not change the
default preset or any existing rule, so it is a minor change.
