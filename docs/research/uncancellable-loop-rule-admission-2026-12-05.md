# Uncancellable Loop Rule Admission, 2026-12-05

## Defect

A function that takes a `context.Context` promises to stop when the context
is canceled. An endless loop in it that blocks on every iteration but never
looks at a context keeps running after cancellation:

```go
func poll(ctx context.Context, jobs <-chan Job) {
	for {
		handle(<-jobs)
	}
}
```

The goroutine and everything it references stay alive until the process
exits, and a graceful shutdown that waits for it runs into its timeout.
DEVELOP-6611 lists the case together with uncancellable sends, which `uncancellable-send` covers.

## Existing Coverage

`busy-select-loop`, `empty-spin-loop` and `defer-in-infinite-loop` look at
other endless-loop mistakes; `abandoned-unbuffered-send` covers one
goroutine-leak shape. No rule checks whether an endless loop observes its
function's context. `go vet` and Staticcheck don't either.

## Contract

In a function declaration or function literal with a `context.Context`
parameter, the rule reports the `for` keyword of a loop without a condition
when both hold:

- **The body can block.** Outside nested function literals, it receives
  from or sends on a channel outside a select with a default case, has a
  select without a default case, or calls `time.Sleep`.
- **The loop ignores every context.** No expression in it has type
  `context.Context`. That excludes a receive from `ctx.Done()`, a check of
  `ctx.Err()`, a derived context, and passing a context to a call.

## Near Misses

Each has a fixture and does not report:

- a select on `ctx.Done()`, a `ctx.Err()` check, or a context derived
  before the loop and waited on inside it;
- a loop whose selects all have a default case;
- a loop with a condition, and a range over a channel;
- a function without a context parameter;
- a goroutine literal that only captures the context, which is checked
  against its own parameters.

## False-Positive Boundary

A loop that blocks but ends when its input channel closes still ignores
cancellation while it waits, so the rule reports it. Code that relies on
the producer closing the channel can suppress the report with that reason.
Passing a context to a call counts as observing it, even when the callee
ignores it. Blocking calls other than channel operations and `time.Sleep`
are not recognized.

## Preset

Ignoring cancellation leaks goroutines and delays shutdown, a correctness
defect, but adding a rule to the default `correctness` preset is an
adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `context.Context` and `time.Sleep`. It
visits each function declaration and literal, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Where to check cancellation, and what to return, is a
program decision.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported two findings, both in tests, and
Glippy itself none:

- `go-feature-flags/fleet_kubernetes_test.go:27`: a test fake's
  compare-and-swap loop that sends one rejection and returns.
- `go-rabbitmq-queues/producer_test.go:245`: a fake publish that polls with
  `time.Sleep` until a one-second deadline.

Both end on their own and are intended. An earlier draft also counted a
select with a default case as blocking and reported `go-log`'s non-blocking
drop-oldest enqueue loop. Not counting such selects removed that false
positive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
