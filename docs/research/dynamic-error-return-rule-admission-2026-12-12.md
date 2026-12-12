# Dynamic Error Return Rule Admission, 2026-12-12

## Defect

An exported function that returns an error created on the spot gives its
callers no stable value to match:

```go
func Find(id int) (*User, error) {
	return nil, errors.New("user not found")
}
```

`errors.Is` cannot tell this error from any other, so callers that need
to react to it compare its text, which breaks when the wording changes.
A package-level sentinel such as `ErrNotFound`, returned directly or
wrapped with `fmt.Errorf("...: %w", ErrNotFound)`, or an error type lets
callers decide. The rule is adapted from golangci-lint's err113
dynamic-error check, one of the policy checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at where errors are
created. `sentinel-error-comparison` reports `==` on errors, err113's
other check. `errors-new-sprintf` reports `errors.New(fmt.Sprintf(...))`,
and `unwrapped-error-format` reports an error formatted without `%w`.
None reports an inline error in a return.

## Contract

The rule reports, outside `_test.go` files, in the body of an exported
function or of an exported method, outside nested function literals, a
return operand that is a call to `errors.New`, or to `fmt.Errorf` whose
format is a constant without a `%w` verb, at the call. err113 reports
such errors anywhere in a function body; the gap analysis narrowed the
port to returns of exported functions, where callers see the error.

## Near Misses

Each has a fixture: a wrap with `%w` and with `%+w`, a returned
sentinel, an error type, an unexported function, an error assigned to a
variable first, a function literal, a format that is not a constant, a
conversion `error(nil)`, a call that does not create an error, and an
exported fake's method in a `_test.go` file.

Positive fixtures cover `errors.New`, `fmt.Errorf` without a wrap verb,
an exported method with a parenthesized call whose format has an escaped
`%%w`, and a format with flags on its verbs.

## False-Positive Boundary

The claim is exact: a reported error is created in the return and wraps
nothing, so `errors.Is` matches it only against itself. Whether a caller
needs to match it is not exact: many such errors report invalid input or
configuration that no caller handles differently.

## Preset

The rule joins `restriction`, as the gap analysis proposed: most hits
below are validation errors no caller needs to match.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `errors.New`, `fmt.Errorf` and constant
formats. It walks each exported function once, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Naming the sentinel or error type is an API decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports 699 returns, 45 of them in the private application monorepo.
Before `_test.go` files were left out it reported 1,359, the rest from
test fakes. A sample shows validation and configuration errors, such as
an invalid limit, an unsupported archive entry or a malformed tag, which
callers report rather than match. Seven go-identity and go-passkey
modules did not load because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
