# Subtest Stops Parent Rule Admission, 2026-12-06

This record admits `subtest-stops-parent` and
`subtest-uses-parent-test`, candidate 1 of DEVELOP-6625.

## Defect

`testing.T.Run` and `testing.B.Run` run the function literal in a new
goroutine and block until it finishes. The [testing package
documentation](https://pkg.go.dev/testing#T.FailNow) says FailNow "must
be called from the goroutine running the test or benchmark function, not
from other goroutines created during the test", and Fatal, Fatalf,
SkipNow, Skip and Skipf call it or its skip twin. When a subtest calls
one of them on the enclosing test's value, runtime.Goexit ends the
subtest's goroutine, not the parent's. The parent's `Run` returns and
the parent goes on executing the statements after it as if it had
stopped, and the testing package's tRunner reports "test executed
panic(nil) or runtime.Goexit: subtest may have called FailNow on a
parent test".

```go
t.Run(name, func(st *testing.T) {
	if err != nil {
		t.Fatal(err) // stops nothing; the parent keeps running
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
  and Skipf called on the parent, and the parent passed to a package
  function of `github.com/stretchr/testify/require`, all of which call
  FailNow on failure.
- `subtest-uses-parent-test` reports every other method call on the
  parent except the read-only Name, Failed, Skipped, Deadline, Context,
  TempDir, Helper, Output and ArtifactDir, and the parent passed as an
  argument to any other call.

## Near Misses

Not reported: calls on the subtest's own parameter, including one that
shadows the parent's name; read-only methods; a literal bound to a
variable before it is passed to `Run`; a `Run` method of another type; a
package-level testing variable; a testing value reached through a field,
such as a suite's `s.t`; storing the parent in a variable; field reads
such as `b.N`; and calls in a `go` statement's literal. The fixtures in
`internal/rulecatalog/testing_subtests_test.go` pin each case.

## False-Positive Boundary

Every `subtest-stops-parent` report is a call that, when it runs, ends
the subtest instead of the parent and lets the parent continue. A suite
that wants to stop the parent from a subtest has no correct way to do it
with these calls, so the boundary is empty. `subtest-uses-parent-test`
reports calls that are correct when meant: a suite can log progress or
register a cleanup on the parent on purpose, and a helper that takes a
`testing.TB` may only read its name.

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

A read-only run over the ten Go modules in `~/Developer/mono/apps` and
the 92 `~/Developer/golib` go-* module roots, test files included,
reported nothing for either rule. go-passkey's test package did not
type-check in the local checkout and was not analyzed. Both repositories
name the subtest parameter `t`, which shadows the parent and leaves no
way to reach it by accident; the rules guard code that names it
differently.

Each file costs one walk, plus one walk of each `Run` literal.

## Compatibility

Two new rules: one in `suspicious`, which the strict and pedantic
profiles enable, and one in the opt-in `restriction` preset. The default
preset is unchanged.
