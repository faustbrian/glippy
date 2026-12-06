# Unconditional Message Ack Rule Rejection, 2026-12-06

## Candidate

DEVELOP-6624 proposed a policy rule for a deferred acknowledgement, such as
`defer msg.Ack()` or a deferred offset commit, in a message handler that
can return an error. The deferred call acknowledges failed deliveries too,
so their work is lost without a retry or a dead letter.

## Decision

Rejected: no supported consumer API lets a handler acknowledge its own
delivery, so the rule has nothing to report in the code it is meant for.
Each of our consumer libraries settles a delivery itself, after the
handler returns, from the handler's result:

- go-queue (`github.com/faustbrian/go-queue/v2`). A worker's handler
  returns an error. `Queue.settle` in `queue.go` calls `Ack` only when the
  handler returned nil, and otherwise `NackFailure` with the classified
  cause, or `Nack`. `job.Message.Ack` and `Nack` are exported so backends
  can attach settlement, but no handler calls them.
- go-rabbitmq-queues. A `DeliveryHandler` returns a `Settlement` value and
  an error; it never touches the channel. `Consumer.handle` in
  `consumer.go` replaces the requested settlement with the configured
  `Failure` settlement whenever the handler returned an error or its
  context ended, so `return rabbitmqqueue.Acknowledge(), err` cannot ack a
  failure.
- go-kafka. A `Handler` returns an error. The consumer commits only the
  last successful record of each partition (`committable` in
  `consumer_parallel.go`), so a failed record's offset is never committed
  by handler code.

## Evidence

A search over the Go apps of the application monorepo and every golib
go-* module found no deferred `Ack`, `Nack`, `Reject` or offset commit
outside tests. The only direct settlement calls are inside the libraries
above (`applySettlement` in go-rabbitmq-queues, `settle` in go-queue,
`CommitRecords` in go-kafka) and one integration harness in go-service
that acknowledges a reclaimed task after checking it. Direct broker
clients (amqp091-go, franz-go, NATS) are imported only by those libraries.
The monorepo uses go-kafka only to produce. None of these sites is a
defect.

## Outcome

No rule is added. A project that settles deliveries by hand with a broker
client can ban the client's settlement methods outside its consumer
adapter with an `api/forbidden-call` recipe.
