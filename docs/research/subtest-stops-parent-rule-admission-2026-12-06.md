# Subtest Stops Parent Rule Admission, 2026-12-06

This record admits `subtest-stops-parent` and
`subtest-uses-parent-test`, candidate 1 of DEVELOP-6625.

## Defect

`testing.T.Run` and `testing.B.Run` run the function literal in a new
goroutine. The [testing package
documentation](https://pkg.go.dev/testing#T.FailNow) says FailNow "must
be called from the goroutine running the test or benchmark function, not
from other goroutines created during the test", and Fatal, Fatalf,
SkipNow, Skip and Skipf end the same way. When a subtest calls one of
them on the enclosing test's value, the message is logged on the parent
and runtime.Goexit ends the subtest's goroutine. What follows depends on
the subtest, as a run with Go 1.27.4 shows:

- In a sequential subtest, the testing package fails the subtest with
  "test executed panic(nil) or runtime.Goexit: subtest may have called
  FailNow on a parent test", and `Run` then ends the parent too, so the
  parent's statements after `Run` never run. A Skip on the parent is
  reported as that failure, not as a skip.
- In a parallel subtest, the test binary panics with "test executed
  panic(nil) or runtime.Goexit", and every test still running in the
  binary is lost.

```go
t.Run(name, func(st *testing.T) {
	if err != nil {
		t.Fatal(err) // fails the subtest instead; panics if it is parallel
	}
})
```

The other methods, Error, Errorf, Fail, Log, Logf, Cleanup, Setenv and
the benchmark timers, do not break control flow, but they attribute the
failure or output to the parent, run the cleanup only when the parent
ends, or change the parent's timers. The failure still fails the run,
but the subtest passes and `go test -run Parent/sub` names the wrong
test.

## Existing Coverage

`goroutine-test-termination` and `testing-goroutine-call` report FailNow
and its relatives from goroutines a test starts with `go`, not from the
goroutine `Run` starts. go vet's testinggoroutine has an experimental
subtest mode that glippy does not enable. No other rule looks at which
testing value a subtest uses.

## Contract

Both rules read only `_test.go` files. For each function literal passed
directly as the second argument of `testing.T.Run` or `testing.B.Run`,
they classify every call that uses a testing value declared outside the
literal: a local variable or parameter of type `*testing.T`,
`*testing.B` or `testing.TB` that is not the literal's own parameter.
Nested `Run` literals are checked on their own, so a middle subtest's
parameter counts as the parent of the subtests inside it. Calls inside a
function literal started by a `go` statement are skipped, because the
goroutine rules already report them.

- `subtest-stops-parent` reports FailNow, Fatal, Fatalf, SkipNow, Skip
  and Skipf called on the parent; the parent passed as the first
  argument, the TestingT position, of a package function of
  `github.com/stretchr/testify/require`, all of which call FailNow on
  failure; and a method call on a `*require.Assertions` variable
  declared outside the subtest and not assigned inside it, such as `r :=
  require.New(t)` before `Run`, which calls FailNow on the test it was
  built for.
- `subtest-uses-parent-test` reports every other method call on the
  parent except the read-only Name, Failed, Skipped, Deadline and
  Context, and the parent passed as any other argument. Helper, TempDir,
  ArtifactDir and Output are reported: they mark the parent's frames,
  tie a directory to the parent's lifetime, or write to the parent's
  output.

Function literals passed to the parent's Cleanup are not walked: they
run on the parent's goroutine when it ends, where FailNow on the parent
is allowed. The Cleanup call itself is reported by
`subtest-uses-parent-test`.

## Near Misses

Not reported: calls on the subtest's own parameter, including one that
shadows the parent's name; the read-only methods; the parent in a later
argument of a require function, which `subtest-uses-parent-test` reports
instead; require assertions built inside the subtest, or assigned there
to an outer variable; calls inside the parent's Cleanup literals; a
literal bound to a variable before it is passed to `Run`; a `Run` method
of another type; a package-level testing variable; a testing value
reached through a field, such as a suite's `s.t`; storing the parent in
a variable; field reads such as `b.N`; and calls in a `go` statement's
literal. The fixtures in `internal/rulecatalog/testing_subtests_test.go`
pin each case.

## False-Positive Boundary

Every `subtest-stops-parent` report is a call that, when it runs, fails
the subtest with the testing package's own diagnosis, or panics the test
binary when the subtest is parallel. A suite that wants to stop the
parent from a subtest has no correct way to do it with these calls, so
the boundary is empty. `subtest-uses-parent-test` reports calls that are
correct when meant: a suite can log progress or register a cleanup on
the parent on purpose, and a helper that takes a `testing.TB` may only
read its name.

## Preset

`subtest-stops-parent` is `suspicious`: every report is a defect.
`subtest-uses-parent-test` is `restriction`, because its reports are
misattribution rather than broken control flow, and some are intended.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types, visit files, skip generated files and packages
with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

None. The subtest's own parameter may be blank, unnamed, or named
differently, and renaming it is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten Go modules in the private application monorepo and
the 92 `~/Developer/golib` go-* module roots, test files included, reported
nothing for either rule. go-passkey's test package did not type-check in the
local checkout and was not analyzed. Both repositories name the subtest
parameter `t`, which shadows the parent and leaves no way to reach it by
accident; the rules guard code that names it differently.

Each file costs one walk, plus one walk of each `Run` literal.

## Compatibility

Two new rules: one in `suspicious`, which the strict and pedantic
profiles enable, and one in the opt-in `restriction` preset. The default
preset is unchanged.
