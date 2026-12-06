# Ack Before Effects Rule Admission, 2026-12-06

## Defect

An acknowledged delivery is gone from the queue. A consumer that
acknowledges a go-queue delivery and only then commits a transaction,
writes a row or calls another service loses the work when that call fails
or the process dies in between:

```go
if err := message.Ack(); err != nil {
	return err
}
return tx.Commit(ctx)
```

go-queue lets a consumer settle by hand: `Worker.Request` returns a
delivery that the caller settles through `core.Acknowledger` or
`*job.Message`, as go-service's reference durability recovery does, and a
run function receives the same `*job.Message`. This is DEVELOP-6624's
second candidate, part of DEVELOP-6600. As in the
[unconditional-message-ack record](unconditional-message-ack-rule-admission-2026-12-06.md),
go-rabbitmq-queues and go-kafka give a handler no call that settles before
its effects.

## Existing Coverage

No Glippy rule reported this.

## Contract

In a block, the rule reports the first statement that itself calls `Ack`
declared in a go-queue `core` or `job` package, as an expression statement,
an assigned or returned value, or in an `if` statement's init or condition,
when a later statement of the same block calls a function whose last
result is an error. An `Ack` in a nested statement list counts too when that
list's path continues after the statement, as in
`if ok { _ = message.Ack() }`; a nested list that ends in a return, a
branch statement or a call to `panic`, such as
`if len(message.Body) == 0 { return message.Ack() }`, leaves first, so its
`Ack` is not followed by the outer block's effects. `errors.New`, `errors.Join`, `fmt.Errorf` and
further settlement calls do not count, and calls in the acknowledging
statement itself, such as its error branch, are not later calls. Function literals are not followed. One finding is
reported per block, and test files are not checked.

## Near Misses

Each has a fixture: effects before the `Ack`, an early `Ack` in a branch
that returns before the effect (an `Ack` in a branch that falls through is
a positive), error constructors and further settlement
calls after it, a call without an error result, an
`Ack` on a type outside go-queue, and the same shapes in a test file.

## False-Positive Boundary

The rule does not know whether the later call is an effect the delivery
stands for: a fallible read or a log write after the `Ack` is reported
too. Calls after the end of an enclosing block are not seen.

## Frequency And Classification

The read-only run described in the
[unconditional-message-ack record](unconditional-message-ack-rule-admission-2026-12-06.md)
found 9 reports, all in go-queue's backend tests (redisstream 5, nsq 1,
valkeystream 3), which acknowledge a delivery and then inspect the backend
with `Stats`, `GroupState`, `Queue`, `Request` or `Shutdown`. None is a
defect; test files are now excluded, and the run finds no report in
production code.

## Preset

The rule joins the opt-in `restriction` preset, because a fallible call
after an `Ack` is not always an effect of the delivery.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits blocks, skips generated files, test files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None: moving the `Ack` changes what happens when the effect fails.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
