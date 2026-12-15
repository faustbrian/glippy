# Unexported Return Rule Admission, 2026-12-07

## Convention

A caller in another package can receive a value of an unexported type
but cannot name the type, so it cannot declare a variable, field, or
parameter of that type, and godoc shows a result the reader cannot
follow:

```go
type client struct{}

func NewClient() *client { return &client{} }
```

Go Code Review Comments and revive's `unexported-return` rule ask
exported functions to return exported types, often an exported
interface that the unexported type implements. The golangci-lint
overlays of the external application codebase enable revive's default
rule set, which includes `unexported-return`. This is part of closing
the revive gaps for DEVELOP-6747.

## Existing Coverage

No Glippy rule reports it. `exported-api-documentation` checks
documentation of the same declarations, not their types.

## Contract

The rule follows revive v1.17.0. It is a types-tier rule on function
declarations and reports, at the result's type expression, the first
result of an exported function, or of an exported method of an exported
receiver type, whose type is an unexported named type or alias, or a
pointer, slice, array, channel, or map built from one, with "exported
func NewClient returns unexported type *client, which can be annoying
to use".

As in revive:

- `_test.go` files and package main are skipped, because nothing can
  import their declarations;
- exported methods of unexported types are skipped, because they
  usually implement an interface such as `sort.Interface`;
- an unexported type nested in a struct, interface, or function type,
  or in a type argument, is not reported, and a type parameter result
  counts as exported;
- only the first offending result of a function is reported.

The receiver type is found through pointers, parentheses, and type
parameter lists, so `func (Table[K, V]) Entry() pair[K, V]` is
reported.

## Near Misses

The catalog fixture does not report unexported functions, exported
aliases of unexported types, imported and predeclared result types,
anonymous struct and function results, type parameter results, exported
result types, functions without results, methods of unexported types,
unexported methods of exported types, a test file, and package main.

## Fix

None. Exporting the type or returning an interface is an API decision.

## Preset

`restriction`, as the ticket decides. Returning an unexported type is a
legitimate way to hide a concrete type behind its methods while still
returning it, so the rule is opt-in. The hit run confirms the rule is not noisy, but
the ticket keeps it opt-in.

## Tier, Generated Files, Versions, And Suppressions

Types tier, because the result type must be resolved through aliases and
imports. It skips generated files and packages with type errors, supports
Go 1.25 and later, and honours ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules reports one
finding, in a private application: an exported method of an exported
resolver type returns an unexported client type. The report is correct;
callers outside the package cannot name the result. golib reports
nothing. Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
Each exported function costs one type lookup per result.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release.
