# Timer Channel Len Rule Admission, 2026-12-04

## Defect

Since Go 1.23 the channel of a `time.Timer` or `time.Ticker` is synchronous:
unbuffered, with capacity 0. The
[Go 1.23 release notes](https://go.dev/doc/go1.23#timer-changes) say that
`len` and `cap` of timer channels now return 0 instead of 1, so code that
polls the channel's length never sees a pending tick:

```go
if len(timer.C) > 0 {
	return expired()
}
```

spf13's go-skills playbook (`go/references/concurrency.md`) says never to
poll `len` or `cap` of a timer or ticker channel, and the
[expert guidance survey](go-expert-guidance-2026-12-04.md) ranks the check
15th. The behavior applies when the main module's `go` line is 1.23 or
later, which every module in Glippy's supported range satisfies.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the call. No Glippy rule
covers it.

## Contract

The rule reports a call of the builtin `len` or `cap` whose single argument
is the `C` field declared by `time.Timer` or `time.Ticker`, selected from a
value, a pointer, a call result, or a struct that embeds the timer.

## Near Misses

These do not report, and each has a fixture: ordinary channels, a user type
with its own `C` field, a user field `C` that shadows an embedded timer's
field, `time.After`'s result, a timer channel copied into a variable first,
and a local function named `len`.

## False-Positive Boundary

Within the contract the call always returns 0 unless the program restores
the old buffered channel with `GODEBUG=asynctimerchan=1`. That setting is a
temporary compatibility switch, so the rule still reports and such a program
needs a reasoned suppression.

## Preset

The defect is incorrect behavior, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the builtin and the exact `time` field. It
visits call expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Replacing the length test with a non-blocking receive
consumes the tick and changes control flow.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported nothing, matching the survey's
0 / 0. The rule is preventive.

Each visited call does constant work: one builtin lookup and, for a `C`
selector, a scan of the two `time` struct types' fields. The focused
benchmark is `BenchmarkTimerChannelLenPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
