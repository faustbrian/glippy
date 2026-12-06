# Unbounded Message Requeue Rule Rejection, 2026-12-06

## Candidate

DEVELOP-6624 proposed a policy rule for a requeue, such as a `Nack` with
requeue or a handler error that the library requeues, on every failure
path with no delivery-count or attempt check and no dead-letter path. A
poison message then loops forever and starves the queue.

## Decision

Rejected: the libraries bound requeues themselves, so a handler that
requests a requeue on every failure is correct and the rule would report
code that is not wrong.

- go-rabbitmq-queues. `boundedSettlement` in `settlement.go` rewrites every
  requested requeue: with `MaxRequeues` set, a quorum queue requeues only
  while the delivery or acquired count is below it; otherwise a delivery
  is requeued at most once, when it was not already redelivered. Anything
  beyond goes to the queue's dead-letter topology.
- go-queue. `job.Message.Validate` rejects a `RetryCount` above
  `MaxRetryCount` (100). The valkeystream worker dead-letters a retryable
  failure once its delivery attempts reach the resolved limit, and a
  permanent or malformed one at once (`terminalFailure` in
  `valkeystream/worker.go`). Infrastructure failures and unlisted
  cancellations stay pending without a ceiling on purpose, because that
  class means broker or settlement uncertainty; which class a handler's
  error gets is the handler's decision, made in its own error mapping, not
  in a requeue call a rule could find. The NSQ backend requires a
  dead-letter attempt limit between 2 and 101.
- go-kafka does not requeue. A failed record's offset is not committed,
  and the consumer's failure policy, which the library refuses when it is
  unbounded (`ErrInvalidFailurePolicy`), retries in process, publishes to a
  retry or dead-letter topic, or stops for redelivery.

## Evidence

Every requeue request in the application monorepo's `apps` and golib,
outside tests, was found with:

```sh
rg -n --type go 'NegativeAcknowledge\(true\)|Reject\(true\)|Requeue: *true' \
  '<private application monorepo checkout>/apps' ~/Developer/golib -g '!glippy/**' -g '!*_test.go'
```

It matches 8 lines: 5 in go-queue's RabbitMQ adapter, whose `resolveFailure`
requeues cancelled and infrastructure failures and failed republishes, and
otherwise republishes a failed delivery with an attempt count and dead-letters
it at the configured maximum; application A's consumer failure settlement in
`rabbitmq_queue_settings.go`, and the 2 requeue branches of the application A
handler below. All 8 go through go-rabbitmq-queues' `boundedSettlement`, so none
can requeue without a bound.

The one application handler that requests requeues,
`TrackingEventQueueFailureHandler.Handle` in application A, returns
`NegativeAcknowledge(true)` for retryable, timeout, cancelled and unknown
failures and `Reject(false)` for permanent ones. Its comment states that it
requeues through the consumer's bounded policy, which `boundedSettlement`
enforces. The rule would report it; it is not a defect. DEVELOP-6605's
retry-shape rules own client-side retry loops.

While checking the go-queue handlers, application B's import worker turned out
to map every unrecognised dispatcher error to the infrastructure class, which
never dead-letters. Whether any dataset handler returns such an error for a
deterministic failure is unconfirmed, so it is recorded as a suspicion on the
application B defect parent, DEVELOP-6306, rather than filed as a defect.

## Outcome

No rule is added.
