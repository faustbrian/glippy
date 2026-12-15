# Retry Without Backoff Rule Admission, 2026-12-06

## Problem

A retry loop that retries at once, or after the same fixed delay, makes every
client that failed together retry together, so one slow dependency turns
into a retry storm. Exponential backoff without jitter spreads the attempts
out but keeps the clients in step. This is the backoff-and-jitter candidate
of DEVELOP-6605 under DEVELOP-6600.

## Existing Coverage

No rule looks at the delay between attempts. `elaborate-sleep` rewrites a
`select` that only waits; it does not judge what is waited for.

## Contract

The rule `retry-without-backoff` uses the retry loop and failure path that
`unbounded-retry` defines and reports the retried call when the failure path:

- never waits;
- waits only constant durations; or
- waits a growing duration in a function that never draws a random number.

A wait is a call to `time.Sleep`, `time.After`, `time.Tick`, `time.NewTimer`
or `time.Timer.Reset`, a call to any function or method whose name contains
sleep, wait, backoff, delay or pause, or a receive from a `time.Ticker`,
which ticks at a fixed period. The wait's duration is its first
`time.Duration` argument.

- A duration is constant when it is a constant expression or a local
  variable whose every assignment is constant.
- A duration grows when it multiplies or shifts, or passes to `math.Pow`, a
  local assigned more than once, such as an attempt counter or a delay that
  the loop doubles, directly or through other locals.
- Growth counts as jittered when the function calls anything in
  `math/rand`, `math/rand/v2` or `crypto/rand`, or any function whose name
  contains rand or jitter.

## Decisions

- Any wait the rule cannot judge counts as proper backoff: a duration read
  from a field or a parameter, computed by a call, or indexed from a
  schedule; a wait with no `time.Duration` argument, such as a backoff
  helper's `Wait(ctx)`; and a receive from any channel other than a timer, a
  ticker or a call. Recognizing golib's `go-retry` and similar helpers by
  name is not needed, because their waits take no constant duration.
- A receive from `time.Timer.C` is judged by the `NewTimer` or `Reset` call
  that set the timer; a receive from a call such as `time.After` or
  `ctx.Done()` is judged by the call.
- `sync` calls such as `WaitGroup.Wait` are not waits between attempts.
- A duration that calls anything other than a conversion, the `min` or
  `max` builtin, or `math.Pow`, `math.Min` or `math.Max`, such as a
  `Retry-After` parser, directly or through locals, is treated as proper
  backoff. A capped `min(delay*2, maxDelay)` still grows.
- A receive or call in the cases of a `select` with a `default` clause does
  not wait; a wait in a clause body, such as `default: time.Sleep(d)`, does.
- A `for attempt := range limit` loop is checked like a counted loop; it is
  the usual tight retry form. Its key changes on every iteration.
- One loop can be reported by this rule and by `unbounded-retry`; they check
  different properties.
- A wait inside a function literal, such as a goroutine, is not on the
  failure path.
- When one wait on the failure path is proper backoff, the loop is not
  reported; otherwise a growing wait without jitter is reported before a
  constant one.
- A linear delay, such as `time.Duration(attempt) * time.Second`, grows and
  needs jitter like an exponential one.
- Test files are excluded.

## Sources

- AWS Builders' Library, "Timeouts, retries, and backoff with jitter", and
  the AWS Architecture Blog, "Exponential Backoff And Jitter": exponential
  backoff alone leaves clients synchronized; full or equal jitter spreads
  them.
- Google SRE book, "Addressing Cascading Failures": use randomized,
  exponential backoff when scheduling retries.

## Fixture

`internal/rulecatalog/retry_loops_test.go`.

Positives: an attempt loop that never waits; an attempt loop whose only wait
is a sleep inside a goroutine, with a `WaitGroup.Wait`, `time.Now` and an
indexed call on the failure path; a receive from a `time.Ticker`; a receive from `time.Tick`; a `select` with a `default`
clause; `for range 3` without a wait; `for attempt := range 5` with
`1<<attempt`; `min(delay*2, maxDelay)`; `math.Min` of `math.Pow`; a
`time.Sleep` of a local assigned a constant and a `select` on `ctx.Done()`
and `time.After` of a named constant; a sleep helper whose delay doubles each
attempt; `time.Duration(1<<attempt) * time.Millisecond`; and
`timer.Reset` with `math.Pow(2, attempt)` seconds.

Near misses: doubling with `rand.N` jitter; a delay passed through a
`jitter` function; a backoff helper's `Wait(ctx)`; a delay indexed from a
schedule; a delay computed by `Next()`; a parameter delay scaled by a
parameter; a constant sleep next to a parameter sleep; a delay incremented
by one; a delay computed by a `retryAfter` call or by `math.Floor`; a receive from a signal
channel; and a worker loop.

## Fix

No fix is offered. Choosing the base, cap and jitter, or a backoff helper, is
up to the caller.

## False-Positive Boundary

Immediate retries of optimistic-concurrency conflicts, such as a
serialization failure or a compare-and-swap conflict, and fixed waits for a
server's rate-limit window are often deliberate. Both are reported, which is
why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over the 10 application modules in the monorepo and all 253
golib modules found 11 reports, none of them a defect:

- `go-external-sort/store.go:793` and `:829`: `for range temporaryAttempts`
  loops that create a temporary directory or file under a fresh random name
  and try again at once when the name already exists. Each attempt uses a
  new name, so this is a collision retry, not a repeated request; waiting
  would add nothing.

- `go-feature-flags/durable.go:228`: a compare-and-swap retried at once on a
  storage conflict, bounded by `MaxStorageRetries`. Optimistic concurrency;
  deliberate.
- `go-rabbitmq-streams/adapters/rabbitmq/consumer.go:405`: one reconnect
  after the session is invalidated, two attempts. Deliberate.
- `go-kafka/kafkatest/consumer.go:316`: a test helper polling a committed
  offset on a 100 ms ticker under a deadline. A poll, not a retry storm.
- Application A `locationmutation`, `shippingimport` and `sourcemutation`
  `postgres_store.go`: serializable transactions retried at once while
  `postgres.IsRetryable` holds, eight attempts, with a context check.
  Deliberate.
- Application B `legacymigrate/postgres_identity_target_store.go:179`: the same
  for deadlocks and serialization failures. Deliberate.
- Application C `address_validation.go:108`: a validation query retried at once
  when the active dataset changed underneath it. Deliberate.
- Application B `carriers/.../client.go:146`: a 429 retried after a
  fixed 10 seconds, five attempts. A wait for the rate-limit window; reading
  `Retry-After` would be better but the code is not wrong.

The module load errors are the same as in the `unbounded-retry` record, and
no module that failed to load has a retry loop.

## Preset

The rule joins `restriction`. Every corpus report is a deliberate immediate
or fixed-delay retry, so it is not a default rule; a project whose retries
all call remote services opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
