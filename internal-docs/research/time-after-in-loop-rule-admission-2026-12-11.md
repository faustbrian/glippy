# Time After In Loop Rule Admission, 2026-12-11

## Defect

`time.After` and `time.Tick` create a new timer or ticker on every call. In
a loop each iteration allocates another one, and a timer abandoned before it
fires, because another select case won, stays in the runtime's timer heap
until it is collected. One `time.Timer` reset per iteration, or one
`time.Ticker` made before the loop, does the same work. This is part of
DEVELOP-7260.

## Sources

The `time` package documentation for `After`, `Tick`, `NewTimer` and
`NewTicker`, and the Go 1.23 release notes on timer collection and the
`asynctimerchan` setting, which Go 1.27 removed.

## Existing Coverage

`elaborate-sleep` covers a select whose only case is `time.After`, and
`retry-loops` reads `time.After` as a wait. The
[SA1015 record](staticcheck-sa1015-time-tick-2026-12-05.md) rejected a
port of Staticcheck's `time.Tick` leak check, because Go 1.23 and later
collect unstopped tickers. This rule does not report a leak: it reports the
allocation a loop repeats, which every supported Go version still makes.

## Version Handling

The ticket asked for the explanation to follow the module's `go` line: a
leak before Go 1.23, an allocation from it. Glippy accepts only modules on
Go 1.25 to 1.27, so the leak explanation would never be shown, and the old
timers come back only when a program built with Go 1.25 or 1.26 sets
`asynctimerchan=1`, which the SA1015 record already decided not to detect.
The rule therefore has one explanation, the per-iteration allocation, and
lists the opt-out as a known limitation.

## Contract

Outside test files, the rule reports `time.After` when it is the received
expression of a select case, as `case <-time.After(d)` or
`case v := <-time.After(d)`, inside the body of a `for` or `range` loop, and
another case of that select, or its default, lets the loop run again. A case
leaves the loop when its last statement is a return, a call to `panic`,
`os.Exit` or a `Fatal` or `Panic` function or `Logger` method of the `log`
package, or a goto or labelled break to a label outside the loop body. A
label inside the body, such as the select's own or a switch's, keeps the
loop going.

It reports `time.Tick` when the loop consumes it on the same iteration: as
the operand of a receive, including a select case, or as the range
expression of a nested loop. A ticker stored or passed on, such as one
started per worker goroutine, is meant to outlive the iteration and is not
reported. Function literals and the bodies of nested loops are checked as
their own loops, so a select in an inner loop is reported once, against the
inner loop.

## Near Misses

Each has a fixture: a polling loop whose only other case returns on
`ctx.Done`; other cases that panic, exit, call `log.Fatal` or
`(*log.Logger).Fatalf`, goto or break out of the loop by a label outside it;
a bare `<-time.After(d)` and a select with only a `time.After` case, which
only sleep; a deadline assigned before the select; a select in a goroutine
literal started by the loop; `time.Tick` passed to a goroutine or stored in
a field per iteration; `time.Tick` and `time.After` outside any loop; a
`range` over `time.Tick`, whose expression runs once; and a test file.

Positives: an idle-timeout select loop, a select with a default, a
parenthesised receive, a break naming the select itself, a break to a
labelled switch and a goto to a label inside the loop, a `continue` case in
an inner loop, the longer of two `time.After` cases, `time.Tick` received in
a range loop body and `time.Tick` as a nested loop's range expression.

## False-Positive Boundary

The rule does not know how often each case fires, so a loop whose other
cases are rare compared with the timeout is reported although the waste is
small. A case that leaves the loop through an `if` with a return in every
branch, or through a helper that never returns, counts as continuing the
loop, so its `time.After` is reported. A timer assigned in the loop and
received later is not followed, and a select in an inner loop whose other
case breaks out of the inner loop is not reported, although the outer loop
abandons a timer each time it enters the inner one again.

## Frequency And Dogfood

A read-only run on 2026-12-11 over the 93 golib modules, Glippy and the ten
modules of a large private application finds no reports. Every `time.After`
in a loop there sits in a select whose other cases return or break out of the
loop, which the rule leaves alone, so the rule is preventive.

## Preset

A report is an avoidable allocation per iteration, not a defect, so the rule
joins the opt-in `performance` preset and not `suspicious`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `time.After`, `time.Tick` and the `log`
and `os` calls. It skips generated files, test files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Where the single timer is created and reset depends on the loop.
