# Ack Before Effects Rule Rejection, 2026-12-06

## Candidate

DEVELOP-6624 proposed a policy rule for an acknowledgement or offset
commit that runs before a later fallible call in the same handler, such as
a transaction commit, a database write or an outbound request. If the
process dies between the two, the delivery is gone and its effect never
happened.

## Decision

Rejected for the same reason as `unconditional-message-ack`, whose record
explains each library: handler code in go-queue, go-rabbitmq-queues and
go-kafka cannot acknowledge before its own effects, because the library
settles only after the handler returns, and only on success. An
acknowledgement that precedes an effect would have to live inside a
library's settlement code, which runs no application effects.

## Evidence

The search described in the
[unconditional-message-ack record](unconditional-message-ack-rule-admission-2026-12-06.md)
found no application call site that acknowledges or commits a delivery.
go-sequencer's queue adapter, which settles through a `Settlement`
interface, acknowledges only after `ExecuteMessage` succeeded and leaves
commit-unknown results unsettled for redelivery (`HandleDelivery` in
`adapters/queue/adapter.go`). No defect was found.

## Outcome

No rule is added.
