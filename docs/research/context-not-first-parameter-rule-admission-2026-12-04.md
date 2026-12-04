# Context Not First Parameter Rule Admission, 2026-12-04

## Defect

A `context.Context` later in a parameter list breaks the convention every
Go source states:

```go
func callAppend(sink Sink, ctx context.Context, record Record) error
```

[Code Review Comments](https://go.dev/wiki/CodeReviewComments#contexts), the
[context post](https://go.dev/blog/context#conclusion), the
[Google style guide](https://google.github.io/styleguide/go/decisions#contexts),
and [Peter Bourgon](https://peter.bourgon.org/go-for-industrial-programming/)
put the context first so readers and tools find a call's cancellation and
deadline scope in one place. A context in the middle hides that the call is
cancellable and makes signatures in a package inconsistent. This is rank 5 of
the [expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck's default set do not check parameter
order. Glippy's policy rule `context/blocking-api-context` checks only that
configured symbols take a context. No Glippy rule checks the position.
revive's `context-as-argument`, ported from golint, does, but it is not on
our lint floor; it reports a second context after a first one, which this
rule exempts as the survey recommends, and it allows configured types before
the context, where this rule exempts only testing types.

## Contract

The rule reports the first `context.Context` parameter that is not the first
parameter of a function type, at the parameter's name or, when unnamed, its
type. Function types include declarations, methods, function literals,
interface methods, named function types, and function types nested in a
parameter, result, or field, which are checked on their own: a callback
parameter `func(string, context.Context)` is reported even when the function
that declares it is not. Aliases and renamed imports of
`context` count, because the rule resolves the type.

It does not report when the first parameter is itself a `context.Context`,
the survey's two-context exemption, or a type from the `testing` package,
such as `*testing.T`, `*testing.B`, or `testing.TB`, because test helpers put
the testing value first.

## Near Misses

These do not report, and each has a fixture: a context first, a lone
context, no parameters, a second context after a first one, contexts after
`*testing.T`, `testing.TB`, and `*testing.B` and an alias of `*testing.T`, a
look-alike interface with a
`Done` method, a variadic `...context.Context`, an unnamed context first, a
context result, and a method whose receiver precedes the context.

## False-Positive Boundary

Every report breaks the convention. Signatures that another package fixes,
such as a method satisfying a third-party interface or a callback type,
cannot be reordered and need a reasoned suppression; none of the sampled hits
were of that kind.

## Preset

The rule joins the `style` preset with the style category, as the survey
recommends.

## Tier, Generated Files, Versions, And Suppressions

The survey listed the tier as syntax; the rule uses types so aliases,
renamed imports, and look-alike types are decided by identity. It visits
function types, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Reordering parameters changes every caller.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported:

- applications: 1 production hit, `executeBulkSplitWrite(client, ctx, ...)`
  in ship's Bring provider, and 13 test hits;
- libraries: 78 production hits and 60 test hits. The largest groups are
  `go-event-sourcing` (19), `go-openapi` (14), `go-authentication` (6), and
  `go-audit` (6). Sampled hits are wrapper helpers that take the dependency
  first, such as `callAppend(sink, ctx, record)` in `go-audit`, and
  instrumentation helpers with a tracer or client first, as the survey found.

Every sampled hit is a real instance of the convention break and none is a
defect. The survey estimated 3 and 74 production hits with a different
syntactic matcher; the counts were not reconciled line by line.
Eight local library checkouts had type errors from work in progress and were
skipped.

Each function type costs one pass over its parameters. The focused
benchmark is `BenchmarkContextNotFirstParameterPackageAnalysis`.

## Compatibility

This is a new rule in the style preset and does not change the default
preset or any existing rule, so it is a minor change. The curated strict and
pedantic profiles, which enable `style`, now include it.
