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
passes, but a failure prints less than `NoError` does. The nil check
ports the equality form of golangci-lint's testifylint error-nil check,
part of the defect subset of testifylint that DEVELOP-6751 ports. The
check of two errors compared by value is glippy's own: testifylint's
error-is-as reports misuse of `Error`, `NoError` and `True` with
`errors.Is` instead, and the claim rests on testify's `ObjectsAreEqual`,
which compares errors with `==` or `reflect.DeepEqual`, never through
their chain.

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
compared values both have interface types that implement `error`, such
as `error` itself, suggesting `ErrorIs` for a sentinel, `ErrorAs` for an
error type or `EqualError`, or `NotErrorIs` for the negative forms, and,
under the message key `testify-error-nil`, one whose values are `nil`,
untyped or converted to an interface as in `error(nil)`, and such an
error, suggesting
`NoError` or `Error`. It reports at the call.

Values of concrete error types and of type parameters constrained by
`error`, which may be instantiated with one, are not reported: they cannot hold a
wrapped error, and comparing a typed nil pointer with `nil` through
`Equal` boxes it into an interface that is never nil, so `NoError` and
`Error` would be wrong advice there. testifylint's other error checks,
such as `Nil(t, err)`, `Error(t, err, target)`,
`True(t, errors.Is(err, target))` and `ErrorIs(t, err, nil)`, are not
ported.

## Near Misses

Each has a fixture: `ErrorIs`, an error message compared as a string, an
error held as `any` compared with an error and with `nil`, `Contains` on
errors, two constants, a typed nil pointer of a concrete error type
compared with `nil`, two values of a concrete error type, an error
compared with a nil pointer converted to a concrete error type, and a
value of a type parameter constrained by `error` compared with `nil`.

Positive fixtures cover errors compared with `Equal`, `NotEqual`,
`require.Exactly`, `Equalf`, `NotEqualValues` and a method expression,
and errors compared with `nil` through `Equal`, `NotEqual`, an
`Assertions` method, `require.EqualValues` and `NotEqualf` with
`error(nil)`.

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
external application codebase, apart from two applications under rework,
reports 10 error equalities, all in go-queue: nine compare a sentinel or
a returned error, such as `context.DeadlineExceeded`, by value, and one
compares an error with a fresh `errors.New`. Each would break if the
code wrapped its error. An eleventh comparison, of a value of a concrete
failure type with an error field, is no longer reported since concrete
error types are left alone. Seven go-identity and go-passkey modules did not
load because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
