# Pointer To Reference Type Rule Admission, 2026-12-04

## Defect

A pointer to an interface, map, channel, or function adds an indirection
that the callee does not need:

```go
func count(seen *map[string]int, key string) int {
	return (*seen)[key]
}
```

These values already refer to their underlying data, so the pointer only
adds a possible nil dereference and a misleading hint that the callee
replaces the value. The [Uber style guide](https://github.com/uber-go/guide/blob/master/style.md#pointers-to-interfaces)
says a pointer to an interface is almost never needed, and
[Code Review Comments](https://go.dev/wiki/CodeReviewComments#pass-values)
and [Ardan Labs](https://www.ardanlabs.com/blog/2017/06/design-philosophy-on-data-and-semantics.html)
pass these types by value. This is rank 6 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck's default set do not report it, and
no Glippy rule covers it.

## Contract

The rule reports the type of a named parameter of a function declaration or
function literal with a body, when the type is a pointer to a type whose
underlying type is an interface, map, channel, or function, and every use of
the parameter in the body is a dereference that is read or a comparison with
nil.

A pointer is needed, so the parameter is not reported, when the body assigns
through it (`*p = v`, including a range target), takes the address of the
dereference, passes the pointer itself on, as to `json.Unmarshal`, reassigns
the parameter, compares it with anything but nil, or calls a
pointer-receiver method through the dereference, as in `(*p).Reset()`. A
function that a `defer` or `go` statement in the package calls, directly or
through a returned function as in `defer trace(&err)()`, including generic
instantiations, and a deferred or started function literal, are also not
reported: such a call evaluates its arguments when the statement runs, so a
pointer is how it reads a value, such as a named error result, that changes
before the function returns.

## Near Misses

These do not report, and each has a fixture: interface methods and function
types, a pointer receiver on a map type, assignment through the pointer,
passing it to a decoder, an error out-parameter written in a deferred
closure, reassigning the parameter, taking `&*p`, a range target through the
pointer, pointers to integers, structs, and slices, a pointer to a type
parameter, a blank parameter, a comparison of two pointers, a function
deferred by name that reads a named error result, a deferred literal, a
deferred function that returns the deferred closure, a function started with
`go`, a deferred generic instantiation, and a pointer-receiver method called
through the dereference.

## False-Positive Boundary

A report is a pointer that the body never needs. A function deferred only
from another package or from an in-package test file, a method that
implements an interface, a function literal that matches a named function
type, or a stub that ignores the parameter would be a false positive and
needs a reasoned suppression. The survey's syntactic count
of 4 application and 7 library parameters was a lower bound for named
interfaces and an upper bound for needed pointers; the body check removes the
decode targets the survey flagged.

## Preset

The rule joins the `pedantic` preset with the style category, as the survey
recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve underlying types and parameter uses. It
visits function declarations and literals, scans the package's defer
statements once per package, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Removing the pointer changes the signature for every
caller.

## Frequency, Cost, And Dogfood

A first read-only run over the external application codebase's Go
applications at `34d19cd7f0` and every module under the local `go-*`
checkouts reported four library parameters, all `operationErr *error` in
`go-event-sourcing`'s otel and gotelemetry adapters. Each function is
deferred with `&err` to read the final named error result, so each was a
false positive. The rule now excludes deferred functions, and a rerun on
those modules reports nothing. The rule has no current hits in our code.
Eight local library checkouts had type errors from work in progress and were
skipped.

Each function costs three walks of its body for every candidate parameter,
plus one walk of the package for defer statements. The focused benchmark is
`BenchmarkPointerToReferenceTypePackageAnalysis`.

## Compatibility

This is a new rule in the pedantic preset and does not change the default
preset or any existing rule, so it is a minor change. The curated pedantic
profile, which enables `pedantic`, now includes it.
