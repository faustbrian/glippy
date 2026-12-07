# Dropped Context Cancellation Rule Admission, 2026-12-05

## Defect

On a path where the caller's context is done, a function returns a new
error that does not carry the cancellation:

```go
select {
case <-ctx.Done():
	return errors.New("worker stopped")
case job := <-jobs:
	return run(job)
}
```

The operation failed because the caller gave up or its deadline passed,
but `errors.Is(err, context.Canceled)` is now false all the way up. Logs,
metrics and alerts count a client hang-up as a server failure, and retry
logic cannot tell an expired deadline from a fault. The
[context package](https://pkg.go.dev/context) documents `Err` and
`context.Cause` as the way to report why a context is done. This is
DEVELOP-6606's second candidate, part of DEVELOP-6600.

## Existing Coverage

No Glippy rule, go vet analyzer or errorlint check looks at this.
`unwrapped-error-format` reports `fmt.Errorf("...: %v", ctx.Err())`, which
also drops the cancellation, but not a new error that never mentions it.

## Contract

In a function whose last result is `error`, the rule reports the last
result of a `return` that is a new error, on a path where the operation's
context is known to be done:

- a path is cancelled inside the body of a select case that receives from
  `Done()`, and inside the then branch of an `if` whose condition, or one
  operand of an `&&` chain in it, is `X.Err() != nil`, `v != nil` where the if's
  init assigns `v` from `X.Err()`, a comparison with `context.Canceled` or
  `context.DeadlineExceeded`, or `errors.Is` with one of them as target;
- the operation's context is a `context.Context` parameter, the `Context()`
  of an `*http.Request` parameter, or a local variable assigned once from
  `context.WithCancel`, `WithCancelCause` or `WithValue` of one of those;
- a new error is a call to `errors.New`, a call to `fmt.Errorf` with no
  `%w`, or a package-level error variable other than `context.Canceled` and
  `context.DeadlineExceeded`.

## Near Misses

These do not report, and each has a fixture: returning `ctx.Err()`,
`context.Cause(ctx)`, `context.Canceled` or a `%w` wrap of any of them;
`nil`, local variables, other calls and composite literals, which may
carry the cause; code after a cancelled `select` or `if`, else branches,
and `||` conditions; returns inside function literals, which are checked as
functions of their own; functions without an error result; a component's
own lifetime context, such as a struct field, whose expiry means the
component is closed and `ErrClosed` is right; a context with its own
deadline from `WithTimeout` or `WithDeadline`, whose expiry the function
may report as its own timeout, including `errors.Is(budget.Err(),
context.DeadlineExceeded)`; a condition that also requires the operation's
context to be live as any operand of its `&&` chain, such as
`ctx.Err() == nil && retry && errors.Is(err, context.DeadlineExceeded)`;
and test files.

## False-Positive Boundary

The first run, which treated every context as the operation's, reported 44
production returns. 21 of those checked a component's own lifetime or an
inner timeout budget, such as go-http-client's `client.context` returning
`ErrClientClosed` and go-queue's workers returning
`ErrQueueHasBeenClosed`; those returns are right and are now excluded. The
boundary that remains is a public API that maps every failure, including
cancellation, to a package-owned error on purpose so that no cause leaks.
The rule cannot see that intent.

`errors.Is(err, context.DeadlineExceeded)` and `err ==
context.DeadlineExceeded` on an error variable count whatever context
produced the error. A function that runs a call under its own budget, as
in `budget, stop := context.WithTimeout(ctx, d)` followed by
`if errors.Is(err, context.DeadlineExceeded) { return ErrTimeout }`, is
reported even though its own timeout, not the caller's, ran out. Checking
`budget.Err()` instead, which the rule treats as a foreign context, or a
suppression with a reason, expresses that.

The rule also misses or over-reports these shapes, each listed in its
known limitations: aliases not derived with a `context.With` function,
such as `ctx := r.Context()` or `ctx := parent`, are not recognised; a
closure's captured context is not its operation's context; a context
parameter the function reassigns still counts; and a `WithCancel` context
that the function cancels itself still counts, so a function that stops
its own work that way and returns a package error is reported.

## Frequency And Classification

A read-only run over the 266 modules under the application monorepo's
`apps` and `~/Developer/golib` found 23 reports, all in production code:

- 19 are go-identity's public HTTP handlers, rate limiters, risk executors
  and session stores, which return `ErrUnavailable`, `ErrRateUnavailable`,
  `ErrEvidenceUnavailable` or `ErrBrowserDeviceDenied` by design, so that
  no backend cause reaches a client;
- 2 are application A's gateway, which records the cancellation for its own
  telemetry before returning an opaque rejection, and its serve command, which
  reports any startup failure as `ErrConfiguration`;
- 1 is application B's carrier event index failure policy, which answers that it
  cannot classify a cancelled cause;
- 1 is go-workflow's worker, which, after cancellation, reports a
  processed result with an invalid decision as `ErrInvalidWorker`, a
  different failure.

None was confirmed as a defect.

## Preset

The rule joins the opt-in `restriction` preset. In our code the remaining
reports are deliberate boundary mappings, but in code without such a
boundary every report loses the cancellation, so a codebase can turn it on.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits function declarations and literals, skips
generated files, packages with type errors and test files, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

No fix is offered: whether to return `ctx.Err()`, `context.Cause(ctx)` or a
wrap is a design decision.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
