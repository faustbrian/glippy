# Obsolete Timer Drain Rule Admission, 2026-12-04

## Defect

Before Go 1.23 a stopped `time.Timer` could leave a stale value in its
buffered channel, so code drained it before reusing the timer:

```go
if !timer.Stop() {
	<-timer.C
}
timer.Reset(delay)
```

Since Go 1.23 the channel is synchronous. The `time.Timer.Stop`
documentation guarantees that any receive from `t.C` after `Stop` returns
blocks rather than receiving a stale value, and that `Stop` returns true when
the program has not received from `t.C` and the timer is running. A probe on
Go 1.27 also showed `Stop` returning true for a timer that had expired but
whose value was never received, and false only after the value was received.
So the drain runs only when the value was already taken: a non-blocking
drain then does nothing, and a blocking drain hangs forever. spf13's
go-skills playbook (`go/references/concurrency.md`) calls "the
buffered-channel dance around `Reset`" obsolete, and the
[expert guidance survey](go-expert-guidance-2026-12-04.md) ranks the check
17th.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the drain. No Glippy rule
covers it.

## Contract

The rule reports an `if` statement with no initializer and no `else` whose
condition is `!t.Stop()` on a `time.Timer` and whose body is exactly
`<-t.C`, or a `select` with an empty `case <-t.C` and an empty `default`,
for the same timer variable or field chain.

## Near Misses

These do not report, and each has a fixture: a drain of another timer or
channel, extra statements in the body, an `else` branch, an initializer, a
positive `t.Stop()` condition, a user type's `Stop`, a type embedding a timer
that declares its own `Stop` or `C`, a select case with a body, a select
without `default` or with another case, a timer returned by a call, such as
`if !one().Stop() { <-one().C }`, and `Ticker.Stop`.

## False-Positive Boundary

With the default synchronous timer channels every report is a drain that
never receives a value. A program built with `GODEBUG=asynctimerchan=1`
restores the buffered channel, where the drain still matters; that
compatibility setting lasts until Go 1.27 and needs a reasoned suppression.

## Fix

`remove-timer-drain` replaces the `if` statement with its `Stop` call,
wrapped in a block when the statement is an `else` branch, and is withheld
when it would discard a comment. It is a suggestion, not a safe fix: under
`asynctimerchan=1` removing a non-blocking drain can leave a stale value, and
removing a blocking drain removes a receive that could otherwise block
forever, which changes behavior. A test applies both shapes through the fix
coordinator and checks the formatted output and a clean second run.

## Preset, Tier, Generated Files, Versions, And Suppressions

The survey places the rule in `style`. It needs types to resolve the `time`
method and field, visits `if` statements, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported 2 production drains, both
non-blocking selects in golib: go-feature-flags' `systemFleetSleeper` and
go-rabbitmq-streams' consumer. The survey's 2 / 2 also counted bare drains in
the postal and ship `testpostgres` helpers; those files carry the
`integration` build tag, so a default run does not load them. All four run
the drain only after a `select` on the context, when the timer value has not
been received, so `Stop` returns true and the drain is dead code. None is a
defect.

Each visited `if` statement does constant work. The focused benchmark is
`BenchmarkObsoleteTimerDrainPackageAnalysis`.

## Compatibility

This is a new rule in the opt-in style preset and does not change the
default preset or any existing rule, so it is a minor change.
