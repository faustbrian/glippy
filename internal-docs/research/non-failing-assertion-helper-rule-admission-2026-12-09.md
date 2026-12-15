# Non-Failing Assertion Helper Rule Admission, 2026-12-09

## Defect

A helper named like an assertion tells every test that calls it that a
mismatch fails the test. When its body cannot fail, every caller passes
whatever the code does:

```go
func assertEqual(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Logf("got %d, want %d", got, want) // Logf, not Errorf
	}
}
```

Coding agents produce this shape when they log instead of failing, or
leave a helper as a stub. This is candidate 6 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

`missing-test-helper-call` uses the same name pattern for helpers that fail
without `t.Helper()`. Nothing reports a helper that cannot fail.

## Contract

The rule reports, at its name, a function or method with a body that:

- is named `assert`, `require`, `must`, `check`, `expect` or `verify`, in
  any case for the first letter, followed by an upper-case letter or
  nothing;
- takes a `*testing.T`, `*testing.B`, `*testing.F` or `testing.TB`
  parameter;
- returns nothing;
- has no failure path by the analysis `never-failing-test` uses, made
  stricter: every in-package function or method the helper calls is
  followed, with or without a testing value, including explicit generic
  instantiations, any other call, to another package or through a
  function value, counts as able to fail, and so does a type assertion
  without the comma-ok form; and
- cannot skip, and calls no `TempDir`, `Setenv`, `Chdir` or `ArtifactDir`,
  which fail when the environment does.

Helpers in non-test files, such as a `testutil` package, are checked too.

## Near Misses

Each has a fixture: a helper that calls `t.Errorf`; one that skips, as a
`requireDocker` helper does; one that calls `t.Chdir`; one that returns a
`bool` its caller may check; one that passes `t` to an assertion library or to an in-package helper
that takes an interface; one that fails through a harness method; one that
calls an in-package `must` that panics, directly or through an explicit
instantiation with one or two type arguments; one that calls a function
value; one that asserts a type without comma-ok, alone or beside another value; one that calls
`regexp.MustCompile`;
one that calls a body-less function with `t`; a name such as `checklist`
whose prefix is not followed by an upper-case letter; and an assertion-named
function without a testing parameter. Positive fixtures cover a helper that
logs instead of failing, an empty helper with a `testing.TB`, a method, a
bare `Must`, helpers that only assert types in the comma-ok form or a type
switch, and a helper in a non-test file.

## False-Positive Boundary

A reported helper either fails to report a mismatch or is misnamed. A
helper that only sets up state, such as `mustSeed(t, db)` without a
failure path, is reported although it asserts nothing; renaming it, or
failing on a setup error, resolves the finding. A helper that calls
anything outside the package is not reported, so the rule misses helpers
that format a message with `fmt` before logging it. Results are excluded
because a `checkX` helper that returns a `bool` leaves the failure to its
caller.

## Preset

The rule joins `suspicious`: an assertion helper that cannot fail is a
defect or a misnomer in every case the contract covers.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the testing types and the in-package
functions it follows. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The missing check is a test decision.

## Frequency, Cost, And Dogfood

The survey's syntax prototype found no hits among 1,972 assertion-named
helpers. The read-only typed run over the Golib modules and the external
application codebase that measured `never-failing-test` reports none
either.

The rule analyzes only assertion-named helpers.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
