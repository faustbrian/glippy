# Error Path Silent Pass Rule Admission, 2026-12-12

## Defect

In a test, an error check whose body only returns, continues or logs lets
an unexpected error pass:

```go
got, err := Parse(in)
if err != nil {
	return
}
```

The bare return ends the test, or the subtest, as a pass; `continue` moves
a table loop to its next case; `t.Log` records the error where nobody
looks. This is candidate 4 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at what a test does with
an error, and no Glippy rule does. `never-failing-test` reports tests with
no failure path at all; this rule reports one error path inside a test
that can otherwise fail.

## Contract

In a `_test.go` file, in a function or function literal that takes a
`*testing.T`, `*testing.B` or `testing.TB`, the rule reports an `if`
statement whose condition, parentheses aside, compares a value of a type
that implements `error` with the predeclared `nil` using `!=`, on either
side, and whose body is not empty and holds only bare returns,
`continue` statements and calls to the test's `Log` or `Logf`. It reports
at the condition. Function literals inside are checked by their own
parameters, so a closure that takes no test is not checked and a subtest
literal is.

The rule leaves alone a bare return from a function with an error result,
which returns the error to its caller, and function literals passed to
`(*testing.F).Fuzz`, because a fuzz target returns to reject an input it
cannot use, as the Go fuzzing tutorial does. The else branch and later
uses of the error do not change the report.

## Near Misses

Each has a fixture: `return err` in a helper, `t.Fatal`, `t.Skip` and
`t.Skipf` bodies, `err == nil`, an empty body, `t.Log` followed by
`t.Error`, `err != nil && false`, a non-error `n != 0`, a pointer
`p != nil`, `return err` in a closure, `break`, `t.Logf` followed by
another call, a channel receive, an assignment, a call through a struct
field, a function in a test file without a testing parameter, a bare
return from a helper with a named error result, a fuzz target, and a non-test
file.

Positive fixtures cover a bare return, `nil != err` with `t.Logf` and an
else branch, `t.Log` with `continue`, a bare return in a subtest with a
concrete error type, a benchmark with `b.Log`, a return and a
parenthesized condition, a `testing.TB` helper, a plain `continue`, and a bare return from a
helper whose only named result is an int.

## False-Positive Boundary

The claim is exact: a reported check never fails the test on a non-nil
error. Whether the error is unexpected is not exact. Many tests return or
continue on purpose, when a case is expected to fail and an earlier
statement already compared the error with the wanted one, or when a
mutated input may be rejected by a constructor before it reaches the code
under test.

## Preset

The rule joins `restriction`, as the survey proposed: the hits below are
deliberate, none a defect.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize error values and testing methods. It
walks each function declaration once, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Whether to fail, skip or document the expected error is
a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
reports 35 checks: 31 in Golib, 15 of them in go-identity, and 4 in the
external application codebase. Seven go-identity and go-passkey modules
did not load because of in-progress work and were not analyzed.

All 35 are deliberate:

- 7 end a table case or differential check that expects an error, after
  an earlier statement compared the error with the wanted one, or with
  another implementation's, and failed on a mismatch.
- 23 skip a mutated, generated or near-limit input that a constructor,
  decoder, registry or calendar operation rejects before the code under
  test runs; such a rejection is the outcome the test accepts.
- 2 stop a fuzz-style helper on an input both sides reject, in a helper
  that the exemption for `Fuzz` literals does not see.
- 1 expects the error: the test fails right after the check when no error
  comes back.
- 1 logs a cleanup error that a fresh database is expected to give, and 1
  tolerates transient errors in a concurrency loop.

Before fuzz targets were exempt, the rule reported 404 checks, almost all
in fuzz targets.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
