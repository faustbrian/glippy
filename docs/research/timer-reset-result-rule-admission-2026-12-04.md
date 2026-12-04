# Timer Reset Result Rule Admission, 2026-12-04

## Defect

`time.Timer.Reset`'s result cannot decide whether to drain the timer's
channel: the new timer can expire between `Reset` returning and the receive,
so the receive takes the new value or blocks:

```go
if !timer.Reset(delay) {
	<-timer.C // may consume the new expiry
}
```

Staticcheck reports this as SA1025. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

`obsolete-timer-drain` reports the drain after `Stop`, not decisions based on
`Reset`.

## Contract

The rule reports a call to `(*time.Timer).Reset` whose result is the
condition of an if, directly, negated, joined with `&&`, or through a local
variable, when a
branch of that if that has a single predecessor receives from a
`<-chan time.Time` in a block it dominates, as Staticcheck does on its IR.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests: an
ignored or printed result, a branch without a receive, a result combined with
`||` or through another variable, a receive after the if, a receive from
another channel, `Ticker.Reset`, and a `Reset` method on another type.

## Parity With Staticcheck

On Staticcheck's SA1025 fixture the rule reports exactly Staticcheck's
positives.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The misuse is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on SSA, which resolves the result to the if that uses it and the dominated blocks of each branch. It skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Since Go 1.23 a timer channel never delivers a stale
value after `Reset`, so the fix is to call `Reset` and drop the drain, but
removing a receive changes the program's blocking behaviour and needs review.
Draining after `Stop` instead would trade this report for one from
`obsolete-timer-drain`.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkMisusedAPIRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
