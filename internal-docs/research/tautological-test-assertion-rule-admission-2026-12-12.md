# Tautological Test Assertion Rule Admission, 2026-12-12

## Defect

A test checks the code under test by comparing what it produced with what
was expected. When both sides are fixed before the test runs, the check
passes or fails whatever the code does:

```go
got := 5
Parse("5") // result discarded
if got != 5 {
	t.Fatalf("got %d", got)
}
```

The same holds when both sides are the same value, as in
`want := got; if got != want`, and for testify's `assert.Equal(t, 5, 5)`
or `assert.True(t, true)`. This is candidate 2 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

`identical-operands` reports `got != got` when both operands are spelled
the same. Nothing reports a variable compared with the literal it was just
assigned, two names for the same value, or testify assertions on fixed
values. `duplicate-call-argument` does not list testify functions.

## Contract

In a `_test.go` file the rule reports:

- the condition of an `if` statement that is a comparison (`==`, `!=`,
  `<`, `<=`, `>`, `>=`) and whose then-branch calls `Error`, `Errorf`,
  `Fail`, `FailNow`, `Fatal` or `Fatalf` of the testing package outside any
  closure;
- a call to testify's `assert` or `require` `Equal`, `EqualValues`,
  `Exactly`, `NotEqual` or `NotEqualValues`, as a package function or an
  `Assertions` method, on its expected and actual arguments;
- a call to testify's `True` or `False` on its value;

when each compared operand is fixed, or both operands are the same SSA
value. An operand is fixed when it is a constant written only with
literals, `true`, `false`, `nil`, operators and conversions, or a local
variable of the function that every assignment in the function sets to
such a constant, or a `var` declaration leaves at its zero value, and that
SSA proves holds a constant where the check reads it.

The syntax-only prototype was unsound: all four of its hits were
variables reset to a literal and then written by a closure that the code
under test called. SSA sees that write: a variable a closure writes, whose
address is taken, or that a loop changes is a load or a phi at the check,
not a constant, so it is never fixed.

Named constants are not fixed, since `runtime.GOOS` and constants in files
with build constraints differ between builds, and neither are variables
assigned from them. A constant any part of which is an `int`, `uint` or
`uintptr` outside the 32-bit range, or the complement of a `uint`, a
`uintptr` or a named or alias type, such as `^uint(0)`, is not fixed
either, since its value differs between 32-bit and 64-bit targets, or
between build-constrained declarations of the type; the complement is
checked itself because on a 32-bit target its value stays in range.
A value or conversion of a named or alias float or complex type is not
fixed,
since build-constrained files may declare it as `float32` in one build
and `float64` in another, and constant arithmetic rounds to the type.
`EqualValues` and `NotEqualValues` on two fixed operands of different
types are not reported, since testify converts between them by type
size, which depends on the target.

Two operands that are the same SSA value are reported only for types whose
values always equal themselves: booleans, integers, strings, pointers,
channels, and structs and arrays built only from them. A float or complex
NaN is unequal to itself, an interface or a type parameter may hold one,
and comparing an interface that holds an uncomparable value panics, so
those types are not reported. Comparisons whose operands are spelled the
same are left to `identical-operands`; testify assertions with the same
argument twice are reported, since nothing else covers them.

## Near Misses

Each has a fixture: a result of the code under test, a variable written
by a closure, a variable a closure sets to a literal, which only SSA
rejects, a variable a loop sets to another literal after the check, one
whose address is passed to a function or taken by a pointer-method call,
`^uint(0)` directly and through a variable, `^uintptr(0)` compared with
the 32-bit maximum, the complement of an alias and of a named type, a sum of a named float
type's constants, a variable of a named float type set to a literal, a variable assigned `runtime.GOOS` through a
parenthesized target,
`EqualValues` on an integer and a float, a method expression on a nil
`Assertions`, `for` and range loop variables compared with their first
value, an `any` value compared with
a copy, a struct with a float field passed to testify with a copy, a type
parameter compared with a copy, a loop variable,
an incremented or `+=`-updated variable, one assigned from `runtime.GOOS`,
a comparison with `runtime.GOARCH`, a named constant, two calls bound
together, a float compared with a copy of itself, identically spelled
operands, a failure call inside a closure, a branch that only logs, a call
of a function-valued field, a variable assigned by a range, testify calls
with a computed argument, `Contains`, two calls of a function, a testify
function without arguments, and a non-test file.

Positive fixtures cover a just-assigned literal, a zero `var error`, a
variable reassigned to another literal, an `else if` between literals,
the complement of an untyped integer, a predeclared float conversion, a
conversion of a literal, a `var` with a literal value, a copy compared
with its source, testify `Equal`, `EqualValues`, `True`, `False`,
`Exactly`, `Assertions` methods, the same argument twice, a channel, an
array and a struct of integers compared with copies, a method
expression, and a benchmark. The near-miss fixture also runs with
32-bit type sizes, and the helper fails on any load diagnostic so a
fixture that stops compiling cannot pass.

## False-Positive Boundary

A reported check cannot change outcome when the code under test changes:
each side is a build-independent constant at that point, or both sides are
one value. A finding is a check that was meant to compare a result, or a
guard on fixture data that cannot fail; a fixture guard documents an
invariant that a comment or a constant expression states as well.

## Preset

The rule joins `suspicious`: a check whose outcome is fixed can never
catch a regression, whatever the test meant by it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs SSA with debug information to map an operand to the value
it holds; it requests it through `SSADebugRule`, like
`ineffective-assignment`. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. What the check should compare is a test decision.

## Frequency, Cost, And Dogfood

The survey found no hits after excluding captured and address-taken
variables. A read-only typed run over 248 Golib modules and the nine
modules of the external application codebase, apart from two applications
under rework, reports 1 check: go-identity's ID tests guard their fixture
with `if low < high { t.Fatal(...) }`, where both are string literals
assigned above. The guard cannot fail; it states an invariant of the
fixture rather than checking the package. Seven go-identity and go-passkey
modules did not load because of in-progress work. The external application
codebase reports none.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
