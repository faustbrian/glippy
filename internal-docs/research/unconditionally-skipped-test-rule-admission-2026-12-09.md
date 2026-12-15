# Unconditionally Skipped Test Rule Admission, 2026-12-09

## Defect

A test whose first statement is a skip never runs:

```go
func TestUpload(t *testing.T) {
	t.Skip("flaky")
	upload(t)
}
```

`go test` reports the skip only with `-v`, so a test quarantined while it
was flaky or unfinished is easily forgotten, and the code it covered goes
untested. This is candidate 10 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

The compiler, `go vet` and Staticcheck do not report it, and no Glippy rule
does. `never-failing-test` leaves such tests to this rule, so a skipped test
is reported once.

## Contract

In `_test.go` files the rule reports, at the skip call, a `Test` function
with one `*testing.T` parameter whose first statement, after any
`t.Parallel()` calls, is a call to `Skip`, `Skipf` or `SkipNow` declared by
the `testing` package.

It does not report a skip behind a condition, such as `testing.Short()`, a
skip after any other statement, including `t.Log`, a skip in a subtest, a
benchmark or a fuzz target, or a skip helper the test calls.

## Near Misses

Each has a fixture: a conditional skip, a skip after an assignment, a
channel receive, a call through a function variable or `t.Log`, a test that
only calls `t.Parallel()`, a skip in a subtest, and a benchmark that skips.
Positive fixtures cover `Skip` with a statement after it, `Skipf` after
`t.Parallel()`, and `SkipNow`.

## False-Positive Boundary

The claim, that the test never runs its body, is exact. A deliberate
quarantine is still reported; it needs a suppression that says why and
until when, which is the point of the rule.

## Preset

The rule joins the opt-in `restriction` preset with the suspicious and
maintainability categories: the finding is always true, but a quarantine
is sometimes deliberate.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell the `testing` methods from look-alikes. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether to delete, fix or keep the test is a test
decision.

## Frequency, Cost, And Dogfood

The survey's syntax prototype found no hits. The read-only typed run over
the Golib modules and the external application codebase that measured
`never-failing-test` reports none either.

The rule reads only the first statements of each test.

## Compatibility

This is a new rule in the opt-in restriction preset. It does not change the
default preset or any existing rule, so it is a minor change.
