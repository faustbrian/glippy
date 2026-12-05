# Once Cached Context Error Rule Admission, 2026-12-05

## Defect

A function passed to `sync.Once.Do` runs with the first caller's context.
When it initializes a value from a call that takes that context and stores
the call's error in a variable that later callers read, the first caller's
cancellation or deadline becomes every later caller's error:

```go
func Connect(ctx context.Context) (*Client, error) {
	clientOnce.Do(func() {
		client, clientErr = dialContext(ctx, address)
	})
	return client, clientErr
}
```

One request that times out or whose client hangs up during the first call
breaks the client for the life of the process. This is the narrow form of
`once-cached-error`, split out under DEVELOP-6621 because caching a
caller's cancellation is almost never intended.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the code. `once-cached-error`
reports the same shape for calls without a context and leaves this one to
this rule, so enabling both reports each site once.

## Contract

The contract is `once-cached-error`'s, restricted to a cached call that
takes a `context.Context` argument:

- one call's results are assigned to an `error` variable and at least one
  other variable or field;
- the error variable outlives the function that calls `Do` and the Once
  value's root;
- the same file reads the variable outside the literal;
- the file doesn't reset the Once;
- the file is not a test file.

## Near Misses

The fixtures shared with `once-cached-error` apply. In particular, a call
without a context argument is not reported by this rule, and a context call
is not reported by `once-cached-error`.

## False-Positive Boundary

A context the initialization owns, such as one from
`context.WithoutCancel(ctx)` or `context.Background()`, still has type
`context.Context` and is reported. Its error is then not the caller's, and
the report needs a reasoned suppression.

## Preset

Caching one caller's cancellation for every other caller is wrong whenever
callers have different contexts, which is the common case for a shared
client. The rule is admitted to the opt-in `suspicious` preset with the
correctness category, under the
[compatibility policy](../compatibility-policy.md). It has no reviewed real
occurrence yet: the corpus has no Once that initializes from a context
call. It is admitted anyway because every finding in its contract is the
defect, unless the context is detached, which the false-positive boundary
describes.

## Tier, Generated Files, Versions, And Suppressions

As for `once-cached-error`: types, one visit per file, generated files,
test files and packages with type errors skipped, Go 1.25 and later, and
ordinary suppressions.

## Fix

No fix is offered. Initializing with a detached context, or keeping the
value only after it succeeds, are both program decisions.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout, and over Glippy itself, reported nothing.
The rule is preventive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
