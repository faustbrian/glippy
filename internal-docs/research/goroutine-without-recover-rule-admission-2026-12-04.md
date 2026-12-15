# Goroutine Without Recover Rule Admission, 2026-12-04

## Defect

A panic that escapes a goroutine terminates the process:

```go
go func() {
	for job := range jobs {
		handle(job)
	}
}()
```

If `handle` panics on one malformed job, every request and job running beside
it dies with the process. Rust contains a thread's panic in its `JoinHandle`;
Go has no equivalent, so a service that wants that containment has to defer a
recover at every goroutine boundary. This ranks fifteenth in the
[strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, Staticcheck, and the application lint floor do not
look for recovery. The policy goroutine rules cover where goroutines start,
not whether they contain panics. No Glippy rule covers it.

## Contract

The rule reports a `go` statement, from the `go` keyword through the function
literal's signature or the called function's name, when it starts:

- a function literal, or
- a function or method declared in the current package, including generic
  functions and methods and explicit instantiations,

and none of the body's leading `defer` statements defers:

- a function literal that calls the builtin `recover` outside nested function
  literals;
- a function whose name contains `recover` in any letter case; or
- a function declared in the current package whose body calls `recover`.

Leading means before the first statement that could panic: declarations and
assignments of constants, names, function literals, composite literals of
those, their addresses, and fields read without a pointer indirection may
come first. A map literal's keys must be such values too, and a constant or
of a comparable type that holds no interface, because hashing an
incomparable dynamic value panics. Leading defers, including the recovering
one, count only when their function value, method receiver, and arguments
are such values, with no pointer followed and no interface method value
taken to reach the method, because Go evaluates them when the defer
statement runs and a nil pointer or interface panics there. A defer after any
other statement does not count, because a panic before it is registered is
not contained. Defers registered before the recovering one run after it, so a
panic while they run is not contained; that is not checked. `defer recover()` does nothing,
because `recover` only stops a panic when a deferred function calls it, so it
does not count either. Whether recovering code re-panics, or a helper whose
name contains `recover` actually recovers, is not checked further.

Goroutines started through function values, other packages' functions,
`errgroup.Group.Go`, and similar helpers are not checked, because their bodies
are not visible. Test files are excluded unless `include-tests` is set.

## Near Misses

These do not report, and each has a fixture: a deferred literal that recovers;
deferred helpers named `recoverPanic` and `Recover`; a deferred package helper
that calls `recover` under another name, including a method of a generic
type; a named package function in another file whose body defers a recover;
panic-free setup before the defer, including map literals with constant,
name, and comparable keys; other defers before the recovering one, including
pointer-receiver methods on pointer names;
function values, calls returning functions, and functions from other
packages. Reported shapes include deferred calls that do not recover, a
recover nested one function deeper or in a helper called from the deferred
literal, `defer recover()`, a defer inside a branch or after the work or after
setup that can panic, a map literal key that can panic or whose type holds an
interface, an earlier defer whose argument can panic or whose method value
follows a pointer or belongs to an interface, a recovering defer whose
argument can panic, named functions, methods, generic methods, and explicit
instantiations without a defer, and literals with arguments.

## False-Positive Boundary

Every report is a goroutine that a panic would take down with the process.
Whether that is a defect is a policy question: crashing on a programming error
is often the intended behavior, especially for servers, waiters, and process
watchers. A project that requires containment enables the rule by exact ID and
writes a reasoned suppression where a crash is intended.

## Preset

The survey expects high noise, and the noise is a policy choice rather than
uncertainty about the analysis, so the rule joins the `restriction` preset,
which is enabled only by exact rule ID, with the safety and suspicious
categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve called functions and the `recover` builtin,
and the package's syntax to read local function bodies. It visits `go`
statements, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. How a recovered panic is reported and whether the
goroutine restarts are program decisions.

## Frequency, Cost, And Dogfood

Over the external application codebase's applications and the reusable `go-*`
modules, the rule reports 143 production goroutines: 35 in the applications and
108 in the modules, led by `go-rabbitmq-queues`, `go-service`, `go-filesystem`,
and an application. The survey's estimate of 58 counted function literals in a
subset; this count adds named functions. Glippy itself has four. A sample of 15
were all instances of the pattern. Six run caller-supplied code, such as Kafka
batch handlers, outbox relay processing, health checks, scheduled jobs, and an
application's provider candidates, where one panicking input stops the whole
service. The other nine are servers, waiters, and process watchers, where a
panic is a programming error and a crash is defensible. None is filed as a
defect, because the choice between crashing and containing is the policy this
rule lets a project make.

A rerun after the stricter defer and map-key checks reports 167 production
goroutines over the same modules. The rule before those checks also reports
167 on today's code, so the checks add no report there; the difference from
143 is code added since the first run.

Each `go` statement costs one walk over the started function's top-level
statements, plus one walk over a local helper's body; the package's function
declarations are indexed once per package. The focused benchmark is
`BenchmarkGoroutineWithoutRecoverPackageAnalysis`.

## Compatibility

This is a new restriction rule, enabled only by exact ID, and does not change
any preset or existing rule, so it is a minor change.
