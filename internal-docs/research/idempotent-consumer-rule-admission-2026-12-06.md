# Idempotent Consumer Rule Admission, 2026-12-06

## Defect

Queues deliver at least once: a broker redelivers a message whose
settlement it never saw, after a crash, a timeout or a lost connection. A
consumer that books, bills or emails without first checking whether it has
already handled the message does it twice. `resilience/idempotent-mutation`
requires go-idempotency on mutating HTTP and JSON-RPC handlers; this is its
consumer-side counterpart, DEVELOP-6624's fourth candidate, part of
DEVELOP-6600.

## Existing Coverage

`resilience/idempotent-mutation` inspects HTTP and JSON-RPC registrations
only. `messaging/outbox-only` covers publishing, not consuming.

## Contract

`resilience/idempotent-consumer` is a policy rule, inactive until
`[lint.policy] idempotent-consumer-packages` lists exact packages or `/...`
trees. In those packages, outside test files, every argument passed to a
parameter of a queue consumer handler type is a registration:

- a go-queue run function, any `func(context.Context, core.TaskMessage)
  error` with go-queue's `core.TaskMessage`, which covers every backend's
  `WithRunFunc` and application helpers that take one;
- a go-rabbitmq-queues `DeliveryHandler`, which covers `OpenConsumer` and
  application runners such as application A's
  `CanonicalConsumerQueueWorkerTaskRunnerInterface.Run`;
- a go-kafka `Handler`, `HandlerFunc`, `BatchHandler` or
  `BatchHandlerFunc`, which covers `Consumer.Run`, `RunOnce` and
  `RunBatchOnce`.

Every registered handler is presumed to have effects. A registration
passes when the handler expression refers to a go-idempotency entry point
(`Middleware.Handler`, `Middleware.Call`, `Middleware.Handle`, `Runner.Run`,
`Processor.Handle` or `Service.Begin`), directly or one hop into a function
or method the current package declares, or when a reasoned
`//analysis:idempotent` marker stands on its own line directly above the
registering call; a marker without a reason is reported. A forwarded
parameter, `nil`, and the arguments of a function that returns a consumer
handler, such as a telemetry wrapper, are not registrations: the call that
passes the handler, or the wrapped result, on is. A handler held in a
local variable is judged by the value of its only assignment in the
package, as in `h, err := wrap(w.handle)`. Handlers set as struct fields,
such as go-kafka's `kafkaservice.ConsumerOptions.Handler` or go-queue's
`queueservice.HandlerOptions.Handler`, are not registrations and are not
checked. The rule is a native
analyzer in `internal/policy/analyzers/idempotentconsumer`, not an
extension of the ported `idempotentmutation` analyzer, whose files are
pinned to their go-analysis digests.

## Near Misses

Each has an analysistest fixture: a handler that calls
`Processor.Handle` one hop away or in a function literal, a handler that
only reads a go-idempotency constant or key, a forwarded parameter, `nil`,
a spread variadic call, a reasoned marker, a wrapper's argument, a local
variable assigned once from a routing expression, an ungoverned package
and a test file. A variable assigned twice, a package-level variable and an
unassigned variable are judged by their name and reported. A marker without a reason, and a
trailing marker comment, are reported.

## False-Positive Boundary

Deduplication that does not go through go-idempotency is not recognized:
a durable plan keyed by the message, an idempotency key checked by a
store, or a natural key with upsert semantics. Such a consumer is correct
and needs the marker with its reason. Deduplication behind an application
interface or more than one hop away is not followed either.

## Frequency And Classification

A read-only run governed each of the 263 Go modules under the monorepo's
`apps` and `~/Developer/golib` as a whole, with this configuration in each
module (`<module>` replaced by its path):

```toml
version = 1

[lint]
profile = "default"

[lint.rules]
"resilience/idempotent-consumer" = "warn"

[lint.policy]
idempotent-consumer-packages = ["<module>/..."]
```

and `glippy lint --config=<file> --only=resilience/idempotent-consumer
--reporter=short ./...` in each module directory. Governing whole modules
over-approximates real configuration, which lists only application
consumer packages. It found 18 reports:

- the application monorepo's three consumers (3): application B's import worker
  (`worker.dispatch` passed to `WithRunFunc`), application A's tracking event
  handler (passed to its RabbitMQ consumer runner), and application C's runtime
  worker (its telemetry-wrapped handler passed to `WorkerOptions`). Each
  deduplicates behind an application interface rather than through
  go-idempotency: application B through the import job's state, application A
  through a durable plan it acknowledges only when complete, and application C
  through the idempotency key its envelope must carry. They are correct and are
  the cases the marker exists for;
- application C's rolling probe script (1), which drives a test queue;
- library internals that a project would not govern (14): go-kafka's
  failure retry wrappers (2) and its `kafkatest` conformance harness (7),
  go-queue's RabbitMQ adapter (1) and examples (3), and go-service's
  reference durability integration (1).

An earlier run, before wrapper arguments were excluded, also reported
application C's raw handler passed to its telemetry wrapper, so the same handler
was reported twice; that run found 19.

None is a confirmed defect, and none was filed.

## Preset

The rule joins the `policy` preset, like `resilience/idempotent-mutation`:
it depends on our own libraries and does nothing until a project names the
packages it governs.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files, test files and packages
with type errors, supports Go 1.25 and later, and honors the
`//analysis:idempotent` marker and ordinary suppressions.

## Fix

None.

## Compatibility

This is a new policy rule and a new `[lint.policy]` key. Configuring the
key never enables the rule; it is selected by its exact ID in
`lint.rules`, so existing configurations are unaffected. This is a minor
change.
