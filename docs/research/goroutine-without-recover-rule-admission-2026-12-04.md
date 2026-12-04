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
- a function or method declared in the current package,

and no top-level statement of that function's body is a `defer` of:

- a function literal that calls the builtin `recover` outside nested function
  literals;
- a function whose name contains `recover` in any letter case; or
- a function declared in the current package whose body calls `recover`.

Goroutines started through function values, other packages' functions,
`errgroup.Group.Go`, and similar helpers are not checked, because their bodies
are not visible. Test files are excluded unless `include-tests` is set.

## Near Misses

These do not report, and each has a fixture: a deferred literal that recovers;
deferred helpers named `recoverPanic` and `Recover`; a deferred package helper
that calls `recover` under another name; a named package function whose body
defers a recover; function values, calls returning functions, and functions
from other packages. A defer placed after the work still counts, which the
known limitations note. Reported shapes include deferred calls that do not
recover, a recover nested one function deeper inside the deferred literal, a
defer inside a branch, named functions and methods without a defer, and
literals with arguments.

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

Over the private application monorepo's applications and the reusable `go-*`
modules, the rule reports 140 production goroutines: 35 in the applications
and 105 in the modules, led by `go-rabbitmq-queues`, `go-service`,
`go-filesystem`, and track. The survey's estimate of 58 counted function
literals in a subset; this count adds named functions. Glippy itself has four.
A sample of 15 were all instances of the pattern. Six run caller-supplied
code, such as Kafka batch handlers, outbox relay processing, health checks,
scheduled jobs, and rate provider candidates, where one panicking input
stops the whole service. The other nine are servers, waiters, and process
watchers, where a panic is a programming error and a crash is defensible.
None is filed as a defect, because the choice between crashing and containing
is the policy this rule lets a project make.

Each `go` statement costs one walk over the started function's top-level
statements, plus one walk over a local helper's body; the package's function
declarations are indexed once per package. The focused benchmark is
`BenchmarkGoroutineWithoutRecoverPackageAnalysis`.

## Compatibility

This is a new restriction rule, enabled only by exact ID, and does not change
any preset or existing rule, so it is a minor change.
