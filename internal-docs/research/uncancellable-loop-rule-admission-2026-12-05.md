# Uncancellable Loop Rule Admission, 2026-12-05

## Defect

A function that takes a `context.Context` promises to stop when the context
is canceled. An endless loop in it that repeats a blocking operation and
has no way out at all keeps running after cancellation:

```go
func poll(ctx context.Context, jobs <-chan Job) {
	for {
		handle(<-jobs)
	}
}
```

The goroutine and everything it references stay alive until the process
exits, and a graceful shutdown that waits for it runs into its timeout.
DEVELOP-6611 lists the case together with uncancellable sends. That rule
was rejected as unsound, see the
[rejection record](uncancellable-send-rule-rejection-2026-12-05.md).

## Existing Coverage

`busy-select-loop`, `empty-spin-loop` and `defer-in-infinite-loop` look at
other endless-loop mistakes; `abandoned-unbuffered-send` covers one
goroutine-leak shape. No rule checks whether an endless loop observes its
function's context. `go vet` and Staticcheck don't either.

## Contract

In a function declaration or function literal with a `context.Context`
parameter, the rule reports the `for` keyword of a loop without a condition
when all of these hold.

**The loop has no way out.** Outside nested function literals, its body
has no `return`, no `goto`, no unlabeled `break` outside an inner loop,
switch or select, no `break` or `continue` whose target encloses this loop
(a label that is not declared inside the body, other than this loop's own
label for `continue`), and no call to `panic`, `os.Exit`, `log.Fatal*`,
`log.Panic*` (functions or `*log.Logger` methods), `runtime.Goexit` or a
`testing` `Fatal`, `Fatalf`, `FailNow`, `Skip`, `Skipf` or `SkipNow`
method.
A loop that leaves on a quit channel, on a helper's result or on a timeout
may observe cancellation through code the rule doesn't follow, so any exit
excludes it.

**The body repeats a blocking operation.** Outside nested function
literals, it does one of these:

- receives from or sends on a channel outside a select with a default case;
- has a select without a default case;
- calls `time.Sleep`.

Statements in a list that ends in a terminating statement run at most
once, so they don't count.

**The loop doesn't notice a closed channel.** A receive with the comma-ok
form, as in `job, ok := <-jobs` or `var job, ok = <-jobs`, alone or in a
select case, sees the channel close the way a range over it does.

**The loop ignores every context.** None of these appears in it:

- an expression of type `context.Context`;
- a variable or field the file assigns from a context's `Done` method, such
  as a hoisted `done := ctx.Done()`;
- a call to a local function variable, assigned or declared with `var`,
  whose literal observes a context.

A function literal inside the loop counts only when the loop calls it
directly. A call the loop starts with a `go` statement doesn't count: the
goroutine may watch the context, the loop doesn't.

A loop nested in a reported loop is part of the same report. Test files
are skipped unless the `include-tests` option is on.

## Near Misses

Each has a fixture and does not report:

- a select on `ctx.Done()`, a `ctx.Err()` check, or a derived context;
- a loop that returns on a quit channel, including one a goroutine closes
  when the context is done;
- a loop that returns when a method such as `p.stopped()` reports true;
- a one-shot select that returns on a result or on `time.After`;
- a loop that leaves through a labeled `break` from a switch;
- a loop that calls a `var stopped = func() bool { ... }` helper;
- a `var job, ok = <-jobs` receive;
- a hoisted `done := ctx.Done()`, and a struct field set from `ctx.Done()`;
- a comma-ok receive, alone and in a select case;
- a compare-and-swap loop whose only send sits in a branch that returns;
- a loop that calls a local `stopped()` helper whose literal selects on
  `ctx.Done()`;
- a loop that blocks only inside a goroutine it starts;
- a loop whose selects all have a default case and don't sleep;
- a loop with a condition, and a range over a channel;
- a function without a context parameter, and a goroutine literal that
  only captures the context;
- a loop in a test file, with `include-tests` off. With it on, the same
  loop reports.

The positive fixtures add a select with a default case that sleeps, a
helper literal the loop never calls, and nested endless loops, which are
reported once.

## False-Positive Boundary

A loop that blocks on a channel whose producer always closes it, without
the comma-ok form, still ignores cancellation while it waits, so the rule
reports it. Code that relies on the producer can suppress the report with
that reason. Passing a context to a call counts as observing it, even when
the callee ignores it. Blocking calls other than channel operations and
`time.Sleep` are not recognized.

## Preset

Ignoring cancellation leaks goroutines and delays shutdown, a correctness
defect, but adding a rule to the default `correctness` preset is an
adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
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

A read-only run over every module under the application codebase's `apps`
and every local `go-*` checkout found 0 production hits, and neither does
Glippy itself. With tests included, an earlier draft reported two test
fakes, `go-feature-flags/fleet_kubernetes_test.go:27` and
`go-rabbitmq-queues/producer_test.go:245`. The first is a compare-and-swap
loop whose send is followed by a return, and the second polls with
`time.Sleep` until a deadline and returns. Both have a way out, so the
narrowed contract excludes them.

The rule is admitted without a reviewed real occurrence. The defect class
is argued from the contract: a loop that repeats a blocking operation, has
no exit and looks at no context cannot stop when its function's context is
canceled.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
