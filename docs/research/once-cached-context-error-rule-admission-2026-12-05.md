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
reports the same shape for every other initializing call, including one
with a detached or stored context. Each site falls under exactly one of the
two rules.

## Contract

The contract is `once-cached-error`'s, restricted to a cached call that
passes the caller's context. That is a parameter of the function that calls
`Do`, passed directly or through a `context.With` function that derives a
cancellable context from it, such as `context.WithValue(ctx, key, v)`.
Each of these must also hold:

- one call's results are assigned to an `error` variable and at least one
  other variable or field;
- the error variable outlives the function that calls `Do` and the Once
  value's root;
- the same file reads the variable outside the literal;
- the file doesn't reset the Once;
- the file is not a test file.

## Near Misses

Each has a fixture and is left to `once-cached-error`:

- `context.Background()`, directly or through a local variable;
- `context.WithoutCancel(ctx)`;
- a context in a package variable;
- a context in a struct field, `h.ctx`;
- a context a constructor captured, used from a closure that calls `Do`
  and doesn't take the context itself.

Neither rule reports a context call whose Once the file resets, or whose
error is a local of the calling function.

## False-Positive Boundary

Every finding passes one caller's cancellation into a value every later
caller shares, so an early cancellation or deadline is cached for all of
them. A program whose every caller shares one long-lived context, passed as
a parameter, still matches. Its cancellation is the process's own, and the
report needs a reasoned suppression.

## Preset

The rule reports only the call that takes the calling function's own
context, the case where a single request's cancellation breaks a shared
value for everyone. Detached and stored contexts, where caching may be
intended, stay with the restriction rule. That makes every finding the
defect in its contract, so the rule is admitted to the opt-in `suspicious`
preset with the correctness category, under the
[compatibility policy](../compatibility-policy.md). It has no reviewed real
occurrence yet: the corpus has no Once that initializes from its caller's
context.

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
