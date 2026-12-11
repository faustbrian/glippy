# Time After In Loop Rule Admission, 2026-12-11

## Defect

`time.After` and `time.Tick` create a new timer or ticker on every call. In
a loop each iteration creates another one. Before Go 1.23 the runtime keeps a
timer until it fires and never collects a ticker, so a select loop whose
other cases keep firing before a long `time.After` timeout piles up live
timers, and `time.Tick` in a loop leaks a ticker per iteration. From Go 1.23
unreferenced timers and tickers are collected, but each iteration still
allocates one. One `time.Timer` reset per iteration, or one `time.Ticker`
made before the loop, does the same work. This is part of DEVELOP-7260.

## Sources

The `time` package documentation for `After`, `Tick`, `NewTimer` and
`NewTicker`, and the Go 1.23 release notes on timer collection and the
`asynctimerchan` setting, which follows the module's `go` line.

## Existing Coverage

`elaborate-sleep` covers a select whose only case is `time.After`, and
`retry-loops` reads `time.After` as a wait. Nothing reports a timer created
on every iteration.

## Contract

Outside test files, the rule reports `time.After` when it is the received
expression of a select case, as `case <-time.After(d)` or
`case v := <-time.After(d)`, inside the body of a `for` or `range` loop, and
another case of that select, or its default, lets the loop run again. A case
leaves the loop when its last statement is a return, a goto, a labelled
break that does not name the select, or a call to `panic`, `os.Exit` or a
`log.Fatal` or `log.Panic` function. It also reports `time.Tick` anywhere in
a loop body, including the headers of nested loops, which run on every
iteration of the outer one. Function literals and the bodies of nested loops
are checked as their own loops.

The message follows the file's Go version, from a `//go:build go1.N` line or
the module's `go` line: before 1.23 it says the timer or ticker is kept, from
1.23 that each iteration allocates one. The rule's minimum Go version is
1.21 so that modules still on the older semantics are checked.

## Near Misses

Each has a fixture: a polling loop whose only other case returns on
`ctx.Done`, other cases that panic, exit, call `log.Fatal`, goto or break out
of the loop by its label, a bare `<-time.After(d)` and a select with only a
`time.After` case, which only sleep, a deadline assigned before the select,
a select in a goroutine literal started by the loop, `time.Tick` and
`time.After` outside any loop, a `range` over `time.Tick`, whose expression
runs once, and a test file.

Positives: an idle-timeout select loop, a select with a default, a
parenthesised receive, a break that names the select itself, `time.Tick` in a
range loop body and `time.Tick` in a nested loop's range expression.

## False-Positive Boundary

The rule does not know how often each case fires, so a loop whose other
cases are rare compared with the timeout is reported although the waste is
small. A case that leaves the loop through an `if` with a return in every
branch, or through a helper that never returns, counts as continuing the
loop, so its `time.After` is reported. A timer assigned in the loop and
received later is not followed. The runtime takes the timer behaviour from the
go line of the main module that builds the program, while the rule reads the
version of the file it checks, so a library on an older go line built into a
newer program gets a message that overstates the cost.

## Frequency And Dogfood

A read-only run on 2026-12-11 over the 93 golib modules, Glippy and the ten
modules of a large private application finds no reports. Every `time.After`
in a loop there sits in a select whose other cases return or break out of the
loop, which the rule leaves alone, so the rule is preventive.

## Preset

From Go 1.23 a report is an avoidable allocation per iteration, not a leak,
so the rule joins the opt-in `performance` preset and not `suspicious`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `time.After` and `time.Tick` and the file
version. It skips generated files, test files and packages with type
errors, supports Go 1.21 and later, and honors ordinary suppressions.

## Fix

None. Where the single timer is created and reset depends on the loop.
