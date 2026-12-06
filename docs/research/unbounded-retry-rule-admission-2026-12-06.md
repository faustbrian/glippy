# Unbounded Retry Rule Admission, 2026-12-06

## Problem

A loop that repeats a failing call until it succeeds, with no attempt limit,
deadline or context check, never gives up. A dependency that stays down keeps
the caller retrying forever and holds whatever the caller holds, and a
cancelled context makes every attempt fail at once, so the loop spins. This
is the unbounded-retry candidate of DEVELOP-6605 under DEVELOP-6600.

## Existing Coverage

`resilience/idempotent-mutation` checks server-side idempotency keys and does
not look at client retry loops. `for-true-loop` and `busy-select-loop` look at
loop syntax, not at whether a failing call can end the loop. No rule reports a
retry without a bound.

## Contract

A retry loop is a `for` statement without a range clause that assigns a
call's error result to a local and either:

- tests that error with `== nil`, alone or as one of the `&&` conjuncts or
  `||` disjuncts of the condition, in an `if` statement whose body ends in
  `return`, `break` of the loop, or a terminating call; or
- tests it with `!= nil`, alone or as an `&&` conjunct, in an `if` statement
  whose body continues the loop, when the loop body ends in `return` or
  `break`.

The call is the latest assignment of that error before the `if`, or the
`if`'s own init. The failure path is the code that runs on an iteration whose
attempt failed: the loop body without the success branch.

The rule `unbounded-retry` reports the call when the loop has no bound. A
condition bounds the loop when it reads something other than the error: a
function-local variable, a package variable that is not an error, or
`context.Canceled` or `context.DeadlineExceeded`. The loop is bounded when
its loop condition, the other operands of an `err == nil || ...` success
test, or the other conjuncts of an `err != nil && ...` retry test bound it,
or when the failure path has an exit that is unconditional, inside a
`select` case, or under a bounding condition. An exit is a `return`, a
`break` or `goto` out of the loop, a `continue` of an outer loop, `panic`,
`os.Exit`, `runtime.Goexit`, a `log` Fatal or Panic function, or a `testing`
method that stops the test.

## Decisions

- A loop that keeps working after a success, such as a worker or a
  consumer, is not a retry loop, because a retry ends when the call
  succeeds.
- A loop whose call reads a value that changes between iterations, such as a
  parent directory, the loop counter or the next candidate, searches rather
  than retries, and is not checked. A value changes between iterations when
  it is declared outside the loop body and assigned in the body or the post
  statement, or declared in the body from a value that changes. A request
  rebuilt in the body each iteration from unchanged values is still a
  retry; one stored in a local declared outside the loop counts as
  changing.
- A `for attempt := range limit` loop is bounded by its range and is not
  reported; `retry-without-backoff` checks it.
- One loop can be reported by this rule and by `retry-without-backoff`;
  they check different properties.
- A condition that reads only the error, such as `if !retryable(err)` or
  `errors.Is(err, errPermanent)`, is not a bound: an error that stays
  retryable keeps the loop going. An error-typed package variable such as a
  sentinel does not count, and neither does a variable whose address the
  condition takes, such as the target of `errors.As`. A variable derived
  from the error, such as a status code, counts as a bound; that is a
  documented false negative.
- The context sentinels are the exception: `errors.Is(err,
  context.Canceled)` is a cancellation check.
- Once another call stores its error in the same variable, as in
  `if err = ctx.Err(); err != nil` or `err = sleep(ctx, d)`, conditions on
  that variable are bounds.
- An `if` that continues the loop on an error-only condition guards what
  follows it, so `if retryable(err) { continue }; return err` is reported
  like `if !retryable(err) { return err }`.
- Package-level stop flags and deadlines, such as `for !stopping` or
  `time.Now().After(deadline)`, are bounds, and so is any condition that is
  not constant and does not read the error, such as `shuttingDown()`.
- The reuse of the error variable lasts until the retried call stores into
  it again. Wrapping it, as in `err = fmt.Errorf("x: %w", err)`, keeps the
  retried error.
- Any bounding condition counts even when nothing changes what it reads.
- A context check is a bound like any other: `ctx.Err()`, a `select` on
  `ctx.Done()`, or a sleep helper that takes the context and whose error ends
  the loop.
- Retries through helpers, recursion and goroutines are not followed.
- A narrower suspicious form, an unbounded retry that also never waits, was
  considered. It has no occurrence in either corpus and would need a third
  rule ID, so it is not added now.
- Test files are excluded.

## Sources

- AWS Builders' Library, "Timeouts, retries, and backoff with jitter": cap
  the number of retries and give up.
- Google SRE book, "Addressing Cascading Failures": limit retries per
  request and use a retry budget.
- `context` package documentation: a cancelled context makes the calls that
  take it return at once.

## Fixture

`internal/rulecatalog/retry_loops_test.go`.

Positives: a `for` loop that sleeps a constant time and returns on success;
a loop bounded only by `!retryable(err) || errors.Is(err, errPermanent)`; a
loop that logs and continues on failure and returns the value; `for err !=
nil`; a labeled loop whose failure path breaks only an inner `range`, a
`switch` and a `select`; a loop whose failure path holds a goroutine literal
that returns, a three-clause inner loop that breaks itself, a labeled inner
loop that breaks itself, and an `errors.As` target; a labeled loop that
continues itself from an inner loop; a request rebuilt from the same inputs
each iteration; `err == nil || !retryable(err)`; `if retryable(err) { continue }; return
err`; an error wrapped with `errors.Join` before an error-only exit; and the
retried call storing into the variable again after a sleep helper.

Near misses: a three-clause attempt loop; a counter checked on the failure
path; a `select` on `ctx.Done()`; a sleep helper whose error returns; a
`ctx.Err()` check that panics; an `else` that returns; a labeled break out of
the loop from an inner loop; a counter checked in a `switch` that calls
`log.Fatal`; a type switch on a parameter; a worker that keeps going after a
success; a loop that tests only `ctx.Err()`; a bounded loop in a function
literal; a `var err error` tested without a call; a parent-directory walk; a
call that reads a value derived from the loop counter; `err == nil ||
attempt == limit`; a `select` whose `ctx.Done()` case calls `t.Fatalf`; a
guarded `runtime.Goexit`; `err != nil && attempt < 5` and
`err != nil && ctx.Err() == nil` retry tests; the error variable reused for
`ctx.Err()` and for a sleep helper; `context.Canceled` and
`context.DeadlineExceeded` checks; a package stop flag and deadline; `if !shuttingDown() { continue }` before
a return; a `for range 3` retry; a `goto` out of the loop; a `continue` of an outer loop; and an unbounded loop
in a `_test.go` file.

## Fix

No fix is offered. The right limit, deadline and cancellation depend on the
caller.

## False-Positive Boundary

A report is a retry loop that only success or an error classification can
end. Startup loops that wait for a dependency forever are reported, and some
programs want exactly that, which is why the rule is opt-in. A bound hidden in
a helper, or in a condition the rule reads as about the error alone, is
reported too.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found no reports. Retry loops there are bounded by an attempt
counter or a deadline and check the context. The rule is preventive.

Eight golib modules reported load errors in that checkout because of
in-progress cross-module changes. In `go-identity/oauth`,
`go-identity/http/scim`, `go-identity/http/session`,
`go-identity/risk/postgres` and `go-passkey` only the test package failed, so
production code was analyzed. `go-identity/reference` loads with
`GOWORK=off` and reports nothing. `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` do not load; neither has a
retry loop.

The rule walks each function's `for` statements once and inspects only
their bodies, so its cost is linear in function size.

## Preset

The rule joins `restriction`. Waiting for a dependency forever is sometimes
intended, so a project that wants every retry bounded opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
