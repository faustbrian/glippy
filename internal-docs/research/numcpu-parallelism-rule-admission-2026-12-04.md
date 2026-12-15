# NumCPU Parallelism Rule Admission, 2026-12-04

## Defect

Parallelism sized from the node's processor count oversubscribes a container:

```go
if config.Workers == 0 {
	config.Workers = runtime.NumCPU()
}
```

Since Go 1.25 the runtime sets GOMAXPROCS from the cgroup CPU limit
([Go 1.25 release notes](https://go.dev/doc/go1.25#container-aware-gomaxprocs)),
but `runtime.NumCPU` still reports every processor the process can see. A pod
limited to two CPUs on a 32-core node therefore starts 32 workers that share
two processors, with the scheduling, memory, and connection cost of 32.
Passing `runtime.NumCPU()` to `runtime.GOMAXPROCS` is worse: it raises the
limit past the CPU quota and turns off the container-aware default.
[Effective Go](https://go.dev/doc/effective_go#parallel) sizes parallelism
from `runtime.GOMAXPROCS(0)` to "honor the user's resource request". This is
rank 1 of the [expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not report `runtime.NumCPU`. No
Glippy rule covers it.

## Contract

The rule reports a `runtime.NumCPU()` call, at its source range, when its
value reaches one of these sizing uses, directly or through parentheses,
conversions, `+`, `-`, `*`, `/`, `%`, `<<`, `>>`, and the `min` and `max` builtins:

- the right side of an assignment or variable declaration, or the value of a
  keyed composite-literal field, whose destination name contains `worker`,
  `concurren`, `parallel`, `goroutine`, `pool`, `thread`, or `procs`,
  ignoring case;
- a length or capacity argument of `make`;
- the argument of `runtime.GOMAXPROCS`; or
- an operand of a `<`, `<=`, `>`, or `>=` loop condition, or the operand of
  `range`.

## Near Misses

These do not report, and each has a fixture: a value stored in a local
variable first, a metrics field such as `LogicalCPUs`, a comparison against a
configured limit, an unkeyed composite-literal element, `runtime.GOMAXPROCS(0)`
assigned to a worker count, look-alike `NumCPU` methods and local functions,
a `!=` loop condition, `make` sized by another value, a `min` result that is
only compared, and multi-value assignments from a call.

## False-Positive Boundary

The survey's prototype found five production calls. Two size worker pools;
the other three compare a configured `MaxWorkers` limit with the CPU count or
record the count as a metric, and the contract excludes all three shapes. A
report can still be deliberate, for example a benchmark that wants every
host processor, which needs a reasoned suppression. A destination name match
is a heuristic: a metric named `NumProcs` or a value such as `threadName`
would match, but no such name was seen. Calls such as
`errgroup.Group.SetLimit` and `semaphore.NewWeighted` are not followed; the
survey found none sized from `runtime.NumCPU`.

## Preset

The rule joins the opt-in `suspicious` preset with the performance and
suspicious categories, as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `runtime.NumCPU`, `runtime.GOMAXPROCS`, and
the builtins. It visits assignments, value specs, keyed fields, calls, and
loops, skips generated files and packages with type errors, supports Go 1.25
and later, the first release whose GOMAXPROCS follows the CPU limit, and
honors ordinary suppressions.

## Fix

No fix is offered. For a worker count, buffer, or loop bound the help
suggests `runtime.GOMAXPROCS(0)`, but a smaller worker count changes
throughput, so the change needs review. For `runtime.GOMAXPROCS(runtime.NumCPU())`
the help says to remove the call instead, because any explicit
`runtime.GOMAXPROCS` setting turns off the container-aware updates, and
`runtime.SetDefaultGOMAXPROCS` restores the default.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported 0
application hits and 6 library hits:

- 2 production: `go-queue` `options.go` (`defaultWorkerCount`) and
  `go-transactional-outbox` `relay/relay.go` (`config.Workers`), the two
  defaults the survey found. Both are real instances; each applies only when
  a caller leaves the worker count unset. They are filed under the golib
  defect parent.
- 4 tests in `go-verkle-tree` that set a `MaxWorkers` limit from the CPU
  count. They are real instances of the shape but only size test work.

Eight local library checkouts had type errors from work in progress and were
skipped, as the rule skips ill-typed packages.

Each visited node does constant work plus a walk of the candidate expression,
with no extra package loading. The focused benchmark is
`BenchmarkNumCPUParallelismPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
