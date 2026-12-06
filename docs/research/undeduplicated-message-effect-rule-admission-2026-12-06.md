# Undeduplicated Message Effect Rule Rejection, 2026-12-06

## Candidate

DEVELOP-6624 proposed a policy rule for a configured message handler that
performs a configured mutation without first consulting the message ID or
an idempotency key through go-idempotency, the consumer-side counterpart of
`resilience/idempotent-mutation`. Because delivery is at least once, such a
handler books, bills or emails twice on redelivery.

## Decision

Rejected: every handler in the code it targets delegates its work through
an application interface, and deduplication happens behind that interface,
so the rule cannot tell a deduplicated handler from one that is not.
Reporting handlers without a visible go-idempotency call would report
every handler, all of which deduplicate; requiring the check only when a
mutation is visible in the handler body would report none.

## Evidence

The application monorepo has three consumer handlers, each a thin adapter:

- postal's `ImportWorker` passes the payload to an import job dispatcher,
  which owns the import job's state;
- track's `TrackingEventQueueFailureHandler` passes the delivery to a
  planner and acknowledges only a completed durable plan;
- location's `runtimeworker.Handler` refuses an envelope without an
  idempotency key and passes it to the scoped, delta or full import runner.

go-sequencer's queue adapter executes messages under ledger-owned
idempotency (`Worker.HandleDelivery`). No handler performs a database
write, carrier call or email directly, and none was found to lack
deduplication. `resilience/idempotent-mutation` inspects HTTP and JSON-RPC
registrations, where the go-idempotency middleware is visible at the
registration; consumer handlers have no such registration point.

## Outcome

No rule is added.
