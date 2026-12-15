# Testify Expected Actual Rule Admission, 2026-12-12

## Defect

testify labels its comparison arguments as expected then actual:

```go
assert.Equal(t, got, 3) // expected and actual swapped
```

When the assertion fails it prints `expected: <the result>, actual: 3`,
the wrong way round, which sends whoever reads the failure after the
wrong value, and `InEpsilon` measures the relative error against the
wrong value. The rule is adapted from golangci-lint's testifylint
expected-actual check, part of the defect subset of testifylint that
DEVELOP-6751 ports. testifylint's go-require check, `require` calls in
goroutines, belongs to `goroutine-test-termination`, which a separate
change extends.

## Existing Coverage

No compiler, `go vet` or Staticcheck check reads testify's arguments.
`tautological-test-assertion` reports testify assertions whose outcome
is fixed, such as `assert.Equal(t, 1, 1)`, and leaves swapped arguments
alone.

## Contract

The rule recognizes calls of testify's `assert` and `require` packages
and of their `Assertions`, as methods or method expressions, and their
`f` variants. It reports a call to `Equal`, `EqualValues`, `Exactly`,
`EqualExportedValues`, `NotEqual`, `NotEqualValues`, `Same`, `NotSame`,
`InDelta`, `InDeltaSlice`, `InDeltaMapValues`, `InEpsilon`,
`InEpsilonSlice`, `IsType`, `IsNotType`, `WithinDuration`, `JSONEq` or
`YAMLEq`, the functions testifylint checks, whose actual argument reads
as an expected value and whose expected argument does not, at the actual
argument. A constant, `nil`, and a composite literal, an address-taken
composite literal or a conversion built only from them, map keys
included, read as expected values.

testifylint also counts any composite literal, `time.Date`, and a
value, its dereference or its `len` whose name matches its
expected-name pattern, such as `want`; in turn this rule counts
conversions to any type and constant builtin calls, which testifylint
does not. The recognition of testify calls is shared with
`tautological-test-assertion`.

## Near Misses

Each has a fixture: the expected value first, two variables, two
constants, a literal expected value with a variable inside the actual
one, two address-taken variables, `Contains`, a conversion of a variable
added to a constant, a map literal with a variable key, and a
non-testify function with the same shape.

Positive fixtures cover `Equal`, `Equalf` with a named constant,
`require.EqualValues` with a conversion, `Same` with an address-taken
literal, `InDelta`, `JSONEq`, an `Assertions` method with `nil`, a slice
literal, a method expression, `IsType`, `NotSame`, `InEpsilon`, and
`require.Exactly` with a map literal.

## False-Positive Boundary

The claim is exact: a reported call has a constant where the expected
value belongs and a computed value where the actual one belongs.

## Preset

The rule joins `suspicious`, as the gap analysis proposed.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve testify's functions and constants. It
reads each call once, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Swapping the arguments is usually right, but it may
reorder side effects of the arguments.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
about 41 of whose test files import testify, reports no swapped
arguments. Seven go-identity and go-passkey modules did not load because
of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
