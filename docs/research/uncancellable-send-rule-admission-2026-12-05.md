# Uncancellable Send Rule Admission, 2026-12-05

## Defect

A function that takes a `context.Context` promises to stop when the context
is canceled. A plain channel send, or a select whose only cases are sends,
blocks until a receiver is ready:

```go
func produce(ctx context.Context, out chan<- Item) {
	for _, item := range items {
		out <- item
	}
}
```

If the receiver stops receiving, the function never returns. It ignores its
deadline and leaks its goroutine, along with everything that goroutine
references. DEVELOP-6611 lists the case together with uncancellable loops.

## Existing Coverage

`abandoned-unbuffered-send` reports the narrow form that leaks for certain:
a goroutine that sends on a local unbuffered result channel which the
parent may stop receiving from. No rule asks every send in a
context-taking function to observe cancellation. `go vet` and Staticcheck
don't either.

## Contract

In a function declaration or function literal with a `context.Context`
parameter, the rule reports each send it can reach without entering nested
function literals:

- a plain send statement;
- the first send of a select that has only send cases and no default.

A send on a local channel made in the same function with a non-zero buffer
is not reported, since a result channel sized for its senders cannot
block.

## Near Misses

Each has a fixture and does not report:

- a send in a select that also receives from `ctx.Done()`;
- a send in a select with a default case;
- a send on a local channel made with a buffer;
- a function without a context parameter;
- a goroutine closure that only captures the context.

## False-Positive Boundary

Many reported sends cannot block in practice. The caller may buffer the
channel, or its receivers may always drain it, and neither is visible in
the sending function. The report then asks for a cancellation path the
program doesn't need. That is why the rule is opt-in. Telling these apart
needs the channel's capacity at its creation and the receivers' lifetime,
which usually live in another function.

## Preset

Every finding is a send that cannot observe its function's cancellation,
which is true of the code, so the rule is admitted rather than rejected.
Because most such sends are safe by an arrangement the rule cannot see, it
is admitted to the opt-in `restriction` preset with the correctness
category. `abandoned-unbuffered-send` remains the default-friendly narrow
form in `suspicious`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `context.Context` and the builtin
`make`. It visits each function declaration and literal, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Whether a send should give up on cancellation, and what
the function returns then, is a program decision.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported 258 sends: 234 in tests and 24 in
production code. None of the production findings is a leak:

- **Buffered result channels:** most send on `done`, `failure` or result
  channels that callers create with a buffer of one per sender, for
  example in `go-http-client/pool.go` and in `postal`'s `doogaltask` and
  `providerexecution` renewal loops.
- **Drained job channels:** some feed a local job channel that worker
  goroutines range over until it is closed, as in `location`'s search
  handler.

Glippy itself reports 11 sends, all in tests that signal progress on
channels the test drains. These numbers are why the rule is opt-in.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
