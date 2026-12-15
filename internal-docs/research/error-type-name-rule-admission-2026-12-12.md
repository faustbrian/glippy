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
each ID's name true to what it reports, lets projects select the two
conventions apart, and keeps `error-variable-prefix` the exact port of
Staticcheck's ST1012, which `//lint:ignore ST1012` suppressions map to;
folding types into it would let those suppressions hide type findings.

## Existing Coverage

No compiler, `go vet` or Staticcheck check names error types.
`error-variable-prefix` reports sentinel variables without an `err`
prefix; Staticcheck's ST1012 is the same variable check.

## Contract

The rule reports a package-level named type, other than an interface or
an alias, whose value or pointer has an `Error() string` method declared
on it, unless its name follows errname: `Error` as its last camel-case
word and no other word `error`; for a slice or array type, `Error` or
`Errors` as its last word and either `error` or `errors` exactly once,
as errname counts them; or a
name all in lower case or all in upper case, such as `timeout` or `EOF`,
which errname accepts as an initialism. It reports at the type name and
suggests a name with the suffix, dropping every `Err`, `Error` or
`Errors` word, using `Xxx` when nothing is left, and keeping the first
letter's case, so `ErrMissing` becomes `MissingError`, `APIErrorCode`
`APICodeError`, `errAPI` `apiError` and `Errors` `XxxError`. A generated
test builds every name of up to three words from `Err`, `Error`,
`Errors`, `API`, `Code`, `Foo`, `err` and `HTTP` and checks that each
suggestion passes the rule's own name check for struct, slice, array and
map types. A slice or array is recognized by its underlying type, while
errname reads the declared type expression.

Unlike errname, a type that gets `Error` by embedding, and an alias of
an error type, are not reported.

## Near Misses

Each has a fixture: `PathError`, `HTTPError`, a slice type
`ValidationErrors`, a slice type `ValidationErrorErrors`, an array type
`BatchErrors`, the all-lower-case
`timeout` and all-upper-case `EOF`, an interface with an `Error` method, a struct that
embeds `error`, a type with only `String`, `Error` methods with a
parameter and with a `[]byte` result, an alias, a sentinel variable, and
a type declared in a function.

Positive fixtures cover a struct with a pointer-receiver `Error`, an
`Err`-prefixed and an `Err`-suffixed type in a grouped declaration, a
slice type whose name does not end in `Errors`, `Errno`, `ErrorResponse`,
`errTimeout`, a map type `FieldErrors`, `ErrorKindError` with the word
twice, and a generic slice type, each with its exact suggestion.

## False-Positive Boundary

The claim is exact: a reported type implements `error` through its own
method and its name lacks the suffix. Whether the name should change is
style, and renaming an exported type breaks callers.

## False-Negative Boundary

A type that gets `Error` by embedding `error` or another error type, an
alias of an error type, and an all-lower-case or all-upper-case name are
not reported.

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
external application codebase, apart from two applications under rework,
reports 120 types, 24 of them in the external application codebase, and
62 in `_test.go` files, 11 of those in the private monorepo, where test doubles such as `panicErrorOnly` are named
for what they do. The rest are error types named for the condition, such
as `Violations`, `Failure` or `discoveryRateDenial`. errname reports test
files too. Seven go-identity and go-passkey modules did not load because
of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
