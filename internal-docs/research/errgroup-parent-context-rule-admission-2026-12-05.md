# Errgroup Parent Context Rule Admission, 2026-12-05

## Defect

`errgroup.WithContext(ctx)` from `golang.org/x/sync/errgroup` returns a
group and a derived context. The
[errgroup documentation](https://pkg.go.dev/golang.org/x/sync/errgroup#WithContext)
says the derived context is canceled the first time a function passed to
`Go` returns a non-nil error, or when `Wait` returns. A function passed to
the group that keeps using the parent context is never told that a sibling
failed:

```go
group, groupCtx := errgroup.WithContext(ctx)
group.Go(func() error {
	return fetch(ctx, id) // keeps running after another fetch fails
})
```

The group still returns the first error, but every other function runs to
completion, so a failing fan-out costs its full time and load. The mistake
reads correctly and passes tests that don't exercise the failure path.
DEVELOP-6621 lists it.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the code. No Glippy rule
covers it: `context-cancel-leak` and the `context/*` rules look at
cancellation functions and stored or background contexts, and `loop-capture`
looks at loop variables captured by `errgroup` closures.

## Contract

The rule finds an assignment of two variables from
`golang.org/x/sync/errgroup.WithContext(parent)`, with `:=` or `=`, where
`parent` is a variable and the derived context is not the blank identifier.
Inside every function literal passed directly to that group's `Go` or
`TryGo`, it reports each use of the `parent` variable once, even when
groups nest.

Cleanup that has to outlive the group's cancellation is exempt:

- the rest of a select case that receives from the `Done` channel of that
  group's own context, or of a context derived from it through
  `errgroup.WithContext` or a `context.With` function, including
  `WithValue`, which shares its parent's `Done`, but not `WithoutCancel`;
- the statements after such a receive in the same block;
- deferred calls and deferred function literals;
- a parent passed straight to `context.WithoutCancel`.

Each nested function literal is checked on its own. A receive inside a
nested goroutine doesn't exempt the function that starts it. The help names
the derived context for the group's work, and `context.WithoutCancel` of
the derived context for cleanup, which the rule doesn't report.

## Near Misses

Each has a fixture and does not report:

- the derived context used in the closure, and a use of the parent outside
  the closure;
- a closure that shadows the parent with the derived context;
- a derived context discarded with `_`, and a zero `errgroup.Group`
  without `WithContext`;
- a look-alike `Go` method on another type, and a named function value
  passed to `Go`;
- a group derived from `context.Background()` while an unrelated `ctx` is
  in scope;
- `group, ctx := errgroup.WithContext(ctx)`, both at function level, where
  it reuses the parameter, and in a nested block, where it shadows it;
- cleanup after `<-groupCtx.Done()`, in the done case of a select written
  before or after the work case, and after a receive on a nested group's
  context or on contexts derived with `WithTimeout` and `WithValue`;
- `defer release(ctx, lease)`, `defer func() { release(ctx, lease) }()`,
  and `context.WithoutCancel(ctx)`.

The positive fixtures cover the work case of a select in both case orders,
a closure whose nested goroutine waits on `groupCtx.Done()` but which
itself uses the parent, and a closure that waits on another group's
context, which doesn't exempt it. A test asserts the help text.

## False-Positive Boundary

Inside the contract a use of the parent ignores the group's cancellation.
Detached work that doesn't follow one of the exempt shapes, such as an
audit write before the closure waits on the group, is still reported and
needs a reasoned suppression. Groups stored in fields, passed to helpers,
or given named functions are not followed. A parent reassigned after the
call, another variable holding the same context, and the
`var group, groupCtx = errgroup.WithContext(ctx)` declaration form are not
tracked either, so the rule misses those rather than guessing.

## Preset

The defect is wasted work and delayed failure, not a crash, and adding a
rule to the default `correctness` preset is an adoption-affecting change
under the [compatibility policy](../../docs/compatibility-policy.md). The rule is
admitted to the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the exact `errgroup` package and the
variables. It visits each file once, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Replacing the parent with the derived context changes
which cancellation the call observes, which the author should confirm.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported nothing, and neither does Glippy
itself. None of those modules calls `errgroup.WithContext` today; only
Glippy's own `loop-capture` rule mentions the package. The rule is
preventive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
