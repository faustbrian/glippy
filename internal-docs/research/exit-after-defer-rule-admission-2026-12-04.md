# Exit After Defer Rule Admission, 2026-12-04

## Defect

`os.Exit` and the `log.Fatal` family end the process without running
deferred calls:

```go
func main() {
	defer flush()
	if err := run(); err != nil {
		log.Fatal(err) // flush never runs
	}
}
```

When a deferred call flushes a writer, closes a file, stops a signal handler,
or releases a lock, the cleanup silently never happens. spf13's go-skills
playbook (`cobra-viper/SKILL.md`, "CLI Package Organization") says `os.Exit`
is never called from any function that holds a live `defer`, and gocritic's
`exitAfterDefer` checks the same shape. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) ranks it 16th.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the call. Glippy's `process-exit`
restriction reports every exit, wherever it is. `gocritic` `exitAfterDefer` runs
in four applications on the monorepo's golangci-lint floor, and the floor
excludes application A, where the one monorepo hit lives.

## Contract

The rule runs on each function's control-flow graph and reports an exact
`os.Exit` call or `log.Fatal`, `Fatalf`, or `Fatalln` package or `Logger`
method call that some path reaches after a `defer` statement of the same
function ran, including through loop back edges. A deferred exit registered
after another defer is reported too, because deferred calls run last in,
first out.

## Near Misses

These do not report, and each has a fixture: an exit before any defer, an
exit on a path where the defer cannot have run because its branch returns, a
defer inside a nested function literal, an exit inside a function literal
returned after a defer, a deferred exit registered before the other defers,
a local function named `Exit`, and `log.Print`.

## False-Positive Boundary

Every report skips at least one deferred call on some path. Whether the
skipped call matters, a `stop` for a signal context against a buffered
writer's `Flush`, is not judged, so the rule stays in the opt-in
`suspicious` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the control-flow tier to tell which defers can have run, and
types to resolve the exit functions. It runs once per function declaration
and literal, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Moving the exit to a caller without live defers is a
program decision.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps` and
the local `go-*` checkouts reported 1 production call in the monorepo and 31 in
golib, plus 21 in tests, matching the survey's 1 / 31. Every production hit is
in a `main` function, mostly golib examples. The sampled skipped calls stop a
signal context, as in application A's provider metadata command,
go-international's generator, and Glippy's own release command. None drops a
flush. All are real instances with low harm today; none is a defect.

The rule does one reachability pass over each function's blocks and one
scan of their nodes. The focused benchmark is
`BenchmarkExitAfterDeferPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
