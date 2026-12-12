# Testify Argument Rules Admission, 2026-12-12

## Defects

DEVELOP-6751 ports the defect subset of golangci-lint's testifylint. Two
of its checks are about the arguments of testify's comparisons:

```go
assert.Equal(t, got, 3)           // expected and actual swapped
assert.Equal(t, ErrNotFound, err) // fails once the error is wrapped
assert.Equal(t, nil, err)         // NoError reports the error better
```

testify labels its comparison arguments as expected then actual, so the
first call prints `expected: <the result>, actual: 3` when it fails. The
second compares errors by value, so wrapping the error with
`fmt.Errorf("load: %w", err)` breaks a test that means to check the
error's identity. The third passes, but a failure prints less than
`NoError` does. The `require` form of testifylint's checks, go-require,
is covered by `goroutine-test-termination`.

## Existing Coverage

No compiler, `go vet` or Staticcheck check reads testify's arguments.
`tautological-test-assertion` reports testify assertions whose outcome
is fixed, such as `assert.Equal(t, 1, 1)`, and leaves both of these
alone.

## Contracts

Both rules recognize calls of testify's `assert` and `require` packages
and of their `Assertions`, as methods or method expressions, and their
`f` variants.

`testify-expected-actual` reports a call to `Equal`, `EqualValues`,
`Exactly`, `EqualExportedValues`, `NotEqual`, `NotEqualValues`, `Same`,
`NotSame`, `InDelta`, `InEpsilon`, `JSONEq` or `YAMLEq` whose actual
argument reads as an expected value and whose expected argument does
not, at the actual argument. A constant, `nil`, and a composite literal,
an address-taken composite literal or a conversion built only from them
read as expected values.

`testify-error-equality` reports a call to `Equal`, `EqualValues`,
`Exactly`, `NotEqual` or `NotEqualValues` whose two compared values both
have types that implement `error`, suggesting `ErrorIs` or `EqualError`,
or `NotErrorIs` for the negative forms, and, under the message key
`testify-error-nil`, one whose values are `nil` and an error, suggesting
`NoError` or `Error`.

## Near Misses

Each has a fixture: the expected value first, two variables, two
constants, a literal expected value with a variable inside the actual
one, two address-taken variables, `Contains`, a conversion of a variable
added to a constant, and a non-testify function with the same shape; and
`ErrorIs`, an error message compared as a string, an error held as
`any` compared with an error and with `nil`, `Contains` on errors, and
two constants.

Positive fixtures cover `Equal`, `Equalf` with a named constant,
`require.EqualValues` with a conversion, `Same` with an address-taken
literal, `InDelta`, `JSONEq`, an `Assertions` method with `nil`, a slice
literal, and a method expression; and errors compared with `Equal`,
`NotEqual` and `require.Exactly`, and with `nil` through `Equal`,
`NotEqual` and an `Assertions` method.

## False-Positive Boundary

Both claims are exact. A swapped call has a constant where the expected
value belongs; an error equality is a value comparison of errors. Some
tests compare errors by value on purpose, such as a fresh
`errors.New("...")`, where `EqualError` is the better assertion, which
the help names.

## Preset

Both rules join `suspicious`, as the gap analysis proposed.

## Tier, Generated Files, Versions, And Suppressions

The rules need types to resolve testify's functions and argument types.
They read each call once, skip generated files and packages with type
errors, support Go 1.25 and later, and honor ordinary suppressions.

## Fix

No fix is offered. Swapping arguments may reorder side effects, and
`ErrorIs` and `Equal` differ for errors that are equal but not in each
other's chain.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports no swapped arguments and 11 error equalities, all in go-queue:
ten compare a sentinel or a returned error, such as
`context.DeadlineExceeded`, by value, and one compares an error with a
fresh `errors.New`. Each would break if the code wrapped its error.
Seven go-identity and go-passkey modules did not load because of
in-progress work and were not analyzed.

## Compatibility

These are new rules in the `suspicious` preset. They add findings for
projects that enable that preset, so they are a minor change with
release notes.
