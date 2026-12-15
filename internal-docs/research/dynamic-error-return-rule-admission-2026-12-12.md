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

The rule reports, outside `_test.go` files and main packages, which
nothing imports, in the body of an exported function or of an exported
method of an exported type, outside nested function literals, a return
operand that is a call to `errors.New`, under any import name, or to
`fmt.Errorf` whose constant format, parsed as fmt parses it, has no `%w`
verb that formats an argument, and that does not spread its arguments
with `...`, at the call. An error created inside a
return operand, such as `fmt.Errorf("load: %w", errors.New("boom"))` or
an `errors.Join` operand, is not reported, and neither are exported
methods of unexported types, although an exported constructor may return
one behind an interface. err113 reports
such errors anywhere in a function body; the gap analysis narrowed the
port to returns of exported functions, where callers see the error.

## Near Misses

Each has a fixture: a wrap with `%w`, `%+w` and `%[1]w`, a returned
sentinel, an error type, an unexported function, an error assigned to a
variable first, a function literal, a format that is not a constant, a
format fmt cannot parse, a call that spreads its arguments, a conversion `error(nil)`, a call that does not
create an error, an inline error inside a wrap, an exported method of an
unexported type, an exported fake's method in a `_test.go` file, and an
exported function in a main package.

Positive fixtures cover `errors.New` under an import alias and a dot
import, `fmt.Errorf` without a wrap verb and with a named constant
format, a generic function, an exported method with a parenthesized call
whose format has an escaped `%%w`, and a format with flags on its verbs.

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
external application codebase, apart from two applications under rework,
reports 653 returns, 30 of them in the external application codebase.
Leaving out `_test.go` files took it from 1,359 to 699, the rest from
test fakes, and leaving out main packages and methods of unexported
types to 653. A sample shows validation and configuration errors, such as
an invalid limit, an unsupported archive entry or a malformed tag, which
callers report rather than match. Seven go-identity and go-passkey
modules did not load because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
