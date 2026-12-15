# Unconditional Message Ack Rule Admission, 2026-12-06

## Defect

go-queue settles a delivery from its run function's result: `Queue.settle`
in `queue.go` calls `Ack` when the run function returned nil, and
`NackFailure` (or `Nack`), which retries or dead-letters the delivery, when
it returned an error. Handlers can still settle by hand:
`core.Acknowledger` and `core.FailureAcknowledger` are public
(`core/worker.go`), `job.Message.Ack`, `Nack` and `NackFailure` are exported
(`job/job.go`), and the run function receives that same `*job.Message`. The
valkeystream backend settles a delivery once, through a `sync.Once`
(`valkeystream/worker.go`), so a run function that calls `Ack` and then
returns an error has its failure acknowledged, and the queue's later
`NackFailure` does nothing:

```go
valkeystream.WithRunFunc(func(ctx context.Context, task core.TaskMessage) error {
	defer task.(*job.Message).Ack()
	return handle(ctx, task)
})
```

A consumer that takes deliveries with `Worker.Request` settles them itself,
as go-service's reference durability recovery does. A deferred `Ack` there
runs on every path, failures included, and loses the work. This is
DEVELOP-6624's first candidate, part of DEVELOP-6600.

go-rabbitmq-queues and go-kafka give a handler no settlement call:
a go-rabbitmq-queues `DeliveryHandler` returns a `Settlement` value, and
`Consumer.handle` replaces it with the configured failure settlement
whenever the handler also returned an error; go-kafka commits only the
last successful record of each partition. The rule does not cover them.

## Existing Coverage

No Glippy rule reported this. `discarded-error` reports an ignored `Ack`
error, not when the `Ack` runs.

## Contract

The rule reports:

- a `defer` statement whose call is a settlement call, or calls a function
  literal that settles in a top-level statement of its body (an expression
  statement, an assigned or returned value, or an `if` statement's init or
  condition) before any statement that can return. A deferred literal that
  chooses from the outcome, such as
  `if err != nil { _ = m.NackFailure(err); return }; err = m.Ack()`, is the
  right shape and is not reported;
- a settlement call in the body of a function literal passed to a go-queue
  `WithRunFunc` option, unless it is the call of a `defer` statement, which
  the first form reports;
- a function or method of the current package passed to `WithRunFunc`
  whose body makes a settlement call, at the argument.

A settlement call is `Ack`, `Nack` or `NackFailure` declared in a go-queue
`core` or `job` package, that is a package of the module
`github.com/faustbrian/go-queue` at any major version and not of a module
whose path merely starts the same way, such as go-queue-control-plane. `WithRunFunc` is any function of that name in a
go-queue package; every backend declares one with the same signature.
Function literals nested in a body are not followed, and test files are not
checked.

## Near Misses

Each has a fixture: a deferred literal that acknowledges or fails from the
outcome, a run function that settles nothing, a forwarded run
function parameter, a function from another package, a settlement inside a
goroutine's function literal, a type outside go-queue with an `Ack` method,
a deferred call that does not settle, and the same shapes in a test file.

## False-Positive Boundary

A run function may settle on purpose, for example to dead-letter a
malformed delivery before the queue retries it. The rule cannot tell that
from a mistake, which is why it is opt-in.

## Frequency And Classification

The ticket counted about 60 files that ack or commit messages. That count
matched method names, not settlement. This command:

```sh
rg -l --type go '\.(Ack|Nack|NackFailure|Reject|CommitRecords|CommitOffsets)\(' \
  ~/Developer/golib -g '!glippy/**' -g '!*_test.go'
```

finds 58 golib files with tests and 15 without. Six of the 15 are HTTP or
domain `Reject` methods in go-identity and go-http-signature. The other 9
files hold 11 queue settlement call sites: go-queue's own `queue.go`,
`job/job.go`, `valkeystream` and its conformance helper,
go-rabbitmq-queues' `applySettlement`, go-kafka's `CommitRecords`,
go-sequencer's queue adapter and go-service's reference durability
recovery. In the application monorepo the same command matches 4 non-test
files, none of which settles a delivery: three are domain `Reject` methods
and one returns go-rabbitmq-queues settlement values from its handler.

A read-only run of this rule and `ack-before-effects` over the 263 Go
modules under the monorepo's `apps` and `~/Developer/golib`:

```sh
glippy lint --only=unconditional-message-ack,ack-before-effects \
  --reporter=short ./...   # in each module directory
```

found no report for this rule. (The 9 reports the first run made were all
`ack-before-effects` in go-queue's own backend tests, which settle by hand
to drive the backend; test files are now excluded.)

## Preset

The rule joins the opt-in `restriction` preset: it has no current hits, and
deliberate settlement inside a run function is possible.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits defer statements and calls, skips
generated files, test files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
