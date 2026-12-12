# Error Type Name Rule Admission, 2026-12-12

## Defect

Go names error types with an `Error` suffix, such as `os.PathError` and
`json.SyntaxError`, so a reader recognizes an error type in
`errors.As(err, &target)` and in signatures:

```go
type BadInput struct{ Field string } // an error, but its name hides it

func (e *BadInput) Error() string { return "bad " + e.Field }
```

The rule is adapted from golangci-lint's errname check for types, one of
the policy checks DEVELOP-6751 ports. errname's check of sentinel
variables, `ErrFoo` and `errFoo`, is `error-variable-prefix`'s, so the
gap analysis proposed extending that rule to types. A separate rule keeps
each ID's name true to what it reports and lets projects select the two
conventions apart.

## Existing Coverage

No compiler, `go vet` or Staticcheck check names error types.
`error-variable-prefix` reports sentinel variables without an `err`
prefix; Staticcheck's ST1012 is the same variable check.

## Contract

The rule reports a package-level named type, other than an interface or
an alias, whose value or pointer has an `Error() string` method declared
on it, when its name does not end in `Error`, or in `Errors` for a slice
or map type, as errname allows. It reports at the type name and suggests
a name with the suffix, dropping an `Err` prefix or suffix so the
suggestion is not `ErrMissingError`.

## Near Misses

Each has a fixture: `PathError`, a slice type `ValidationErrors`, a map
type `FieldErrors`, an interface with an `Error` method, a struct that
embeds `error`, a type with only `String`, `Error` methods with a
parameter and with a `[]byte` result, an alias, a sentinel variable, and
a type declared in a function.

Positive fixtures cover a struct with a pointer-receiver `Error`, an
unexported named int, an `Err`-prefixed and an `Err`-suffixed type in a
grouped declaration, and a slice type whose name does not end in
`Errors`.

## False-Positive Boundary

The claim is exact: a reported type implements `error` through its own
method and its name lacks the suffix. Whether the name should change is
style, and renaming an exported type breaks callers.

## Preset

The rule joins `restriction`, as the gap analysis proposed.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to find the `Error` method. It reads each type
declaration once, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered, because renaming an exported type breaks callers.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports 129 types, 24 in the private application monorepo and 62 in
`_test.go` files, where test doubles such as `panicErrorOnly` are named
for what they do. The rest are error types named for the condition, such
as `Violations`, `Failure` or `discoveryRateDenial`. errname reports test
files too. Seven go-identity and go-passkey modules did not load because
of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
