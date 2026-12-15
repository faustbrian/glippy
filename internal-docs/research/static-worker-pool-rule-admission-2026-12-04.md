# Static Worker Pool Rule Admission, 2026-12-04

## Defect

A static worker pool starts a fixed number of goroutines up front, each
looping over a shared jobs channel:

```go
jobs := make(chan job)
var wait sync.WaitGroup
wait.Add(workers)
for range workers {
	go func() {
		defer wait.Done()
		for current := range jobs {
			process(current)
		}
	}()
}
for _, item := range items {
	jobs <- item
}
close(jobs)
wait.Wait()
```

The pool size, the jobs channel, the close, and the wait have to be kept
consistent by hand. An early return between starting the pool and closing
the channel, such as a canceled context while feeding it, leaks every worker.
Errors need a side channel or a result slice. A bounded spawn per item
expresses the same limit with less code: `errgroup.Group` with `SetLimit`
blocks `Go` when the limit is reached and returns the first error from
`Wait`.

Our concurrency policy, adopted in DEVELOP-6422 from spf13's
[go-skills](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md)
("Don't hand-roll a semaphore channel or a rigid worker pool when this
exists"), prefers the bounded spawn. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) records that the
Go team's own [pipelines post](https://go.dev/blog/pipelines#bounded-parallelism)
and Effective Go use fixed pools, so this is a policy, not a defect class.

## Existing Coverage

The compiler, `go vet`, staticcheck, and the golangci-lint floor do not
report it. The policy rule `lifecycle/unbounded-goroutine-fanout` currently
accepts a fixed pool as a valid bound, the opposite direction.

## Contract

The rule checks counting loops: a range over an integer, or a `for` loop
whose condition compares an integer variable that its post statement
increments or decrements. For each `go` statement directly in the loop body,
outside nested loops and function literals, it reports the statement, from
`go` to the end of the function literal's signature or the callee, when the
goroutine is a worker:

- a function literal that reads a channel declared outside the loop; or
- a function literal or a function declared in the same package, called with
  such a channel as an argument, that reads that parameter.

Reading means ranging over the channel, or receiving from it inside a loop,
including in a `select`, and using the received value. A bare receive such
as `<-stop` or `case <-stop:` only waits for a signal and does not count, so
pollers that share a stop channel are not reported. A receive in a `for`
loop's init statement runs once and does not count either.

The channel may be a local, a parameter, a package-level variable, or a
field reached from one. The message names the channel, and the help
suggests `errgroup.Group` with `SetLimit` or a semaphore.

## Near Misses

These do not report, and each has a fixture in which only the gate under
test keeps a worker that ranges over a shared channel from reporting: a
range over a slice; a `for` loop whose condition does not use the counter,
whose post statement is not an increment, or whose counter is a float; a
worker method `go p.drain(jobs)`; a named worker given a channel made inside
the loop; a `go` statement in a nested range over items. Other near misses
with fixtures: a goroutine that ranges over a slice; a poller that waits on
a shared stop channel and `time.After`; a receive in a `for` init statement;
a start barrier or a single receive; a channel made inside the loop;
producers that only send; a worker method `go p.run()`; a worker from a
function value; a worker loop inside a nested function literal; a loop
without a counter, such as `for !done()`; and a `go` statement inside a
function literal in the loop. Positive fixtures cover a range over an
integer parameter and a typed integer, a counting `for` loop with a
`select` worker, the counter on the right of the condition with `+=`, a
`!=` condition, a named worker function, a generic variadic worker, a
function literal given the channel as an argument, a `min` bound, a
decrementing loop, a range without a value, a field channel, a
package-level channel, a `case <-quit:` before `case current := <-jobs:`
that names `jobs`, and nested counting loops reported once.

## False-Positive Boundary

Every report is a fixed pool. A pool is a valid design where workers hold
expensive per-worker state, such as a connection, or must preserve a
per-worker order; those need a reasoned suppression. Pools started through
methods, helpers of other packages, `sync.WaitGroup.Go`, or
`errgroup.Group.Go` are not found.

## Preset

The rule joins the opt-in `restriction` preset and is enabled only by exact
rule ID, as the expert guidance survey recommends, because the Go team's own
examples use fixed pools and a curated preset would contradict them.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify integer loops, channel types, and the
variables channels are rooted at. It runs once per loop, plus one walk of a
same-package worker's body, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Replacing a pool with `errgroup.Group` changes how
errors, cancellation, and results flow.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase's applications and
the reusable `go-*` modules reports 18 pools: 17 in production code and 1 in
a test, 8 in the applications and 10 in the modules, including the known
`go-validation` `async.go` pool and one in Glippy's own CLI runner. All 18
are the pattern: `for range workers` around a goroutine that ranges over a
jobs channel, usually of indexes into a result slice, joined by a
`sync.WaitGroup`; three load generators range over a channel of request
tokens. A first version also counted bare receives and reported two test
pollers that wait on a start barrier and a shared stop channel; those are
no longer reported. Each could be an `errgroup.Group` with `SetLimit`. None is
filed as a defect, because the rule enforces a policy preference.

The focused benchmark is `BenchmarkStaticWorkerPoolPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
