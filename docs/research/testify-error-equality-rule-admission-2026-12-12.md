# Testify Error Equality Rule Admission, 2026-12-12

## Defect

testify's equality assertions compare errors by value:

```go
assert.Equal(t, ErrNotFound, err) // fails once the error is wrapped
assert.Equal(t, nil, err)         // NoError reports the error better
```

The first breaks as soon as the code wraps the error with
`fmt.Errorf("load: %w", err)`, although the test means to check the
error's identity; `assert.ErrorIs` follows the wrap chain. The second
passes, but a failure prints less than `NoError` does. The rule is
adapted from golangci-lint's testifylint error-is-as and error-nil
checks, part of the defect subset of testifylint that DEVELOP-6751
ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check reads testify's arguments.
`deep-equal-errors` reports `reflect.DeepEqual` on errors, and
`tautological-test-assertion` reports assertions whose outcome is fixed;
neither looks at testify's equality assertions on errors.

## Contract

The rule recognizes calls of testify's `assert` and `require` packages
and of their `Assertions`, as methods or method expressions, and their
`f` variants, through the recognizer `testify-expected-actual` and
`tautological-test-assertion` share. It reports a call to `Equal`,
`EqualValues`, `Exactly`, `NotEqual` or `NotEqualValues` whose two
compared values both have types that implement `error`, suggesting
`ErrorIs` or `EqualError`, or `NotErrorIs` for the negative forms, and,
under the message key `testify-error-nil`, one whose values are `nil` and
an error, suggesting `NoError` or `Error`. It reports at the call.

## Near Misses

Each has a fixture: `ErrorIs`, an error message compared as a string, an
error held as `any` compared with an error and with `nil`, `Contains` on
errors, and two constants.

Positive fixtures cover errors compared with `Equal`, `NotEqual` and
`require.Exactly`, a concrete error type, and errors compared with `nil`
through `Equal`, `NotEqual` and an `Assertions` method.

## False-Positive Boundary

The claim is exact: a reported call compares an error by value. Some
tests do so on purpose, such as with a fresh `errors.New("...")`, where
`EqualError` is the better assertion, which the help names.

## Preset

The rule joins `suspicious`, as the gap analysis proposed.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve testify's functions and the argument
types. It reads each call once, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered, because `ErrorIs` and `Equal` differ for errors that
are equal but not in each other's chain, such as two values of a
comparable struct error type.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports 11 error equalities, all in go-queue: ten compare a sentinel or
a returned error, such as `context.DeadlineExceeded`, by value, and one
compares an error with a fresh `errors.New`. Each would break if the
code wrapped its error. Seven go-identity and go-passkey modules did not
load because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
