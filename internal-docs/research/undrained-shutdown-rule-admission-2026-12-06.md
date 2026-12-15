# Undrained Shutdown Rule Admission, 2026-12-06

## Decision

Rejected. The relationship the rule would check, between the workers an
entrypoint starts and the shutdown that must wait for them, runs through
calls into other packages in every entrypoint of the corpus, so no rule
over one function or one package can decide it, and a narrower syntactic
form would only find code shapes nobody writes.

This is candidate 2 of DEVELOP-6610, in the
[scaling and stability queue](../../docs/rule-roadmap.md#scaling-and-stability-queue).

## Defect

A graceful shutdown that stops the HTTP server but not the queue
consumers, worker pools and outbox relays started next to it drops their
in-flight work on every deploy: the process exits once `Shutdown` returns,
while those goroutines are still handling messages. The candidate was a
rule that reports, in a `main` package or configured entrypoint, a
signal-triggered shutdown that calls `http.Server.Shutdown` or a similar
method without stopping and waiting for the consumers, workers and relays
the same entrypoint started.

## Existing Coverage

`shutdown-with-done-context` reports a `Shutdown` that receives an already
canceled context. `lifecycle/no-global-goroutine`,
`lifecycle/no-constructor-goroutine` and `lifecycle/cleanup-ownership`
cover goroutine and cleanup ownership. None checks that a shutdown waits
for what its entrypoint started.

## Why A Rule Can't Decide It

The rule needs three facts: what the entrypoint started, which of those
handle work that must drain, and whether the shutdown path stops and waits
for each. In the corpus, none of them is visible where the signal is
handled:

- Application A's `main` creates the signal context and passes it to
  `bootstrap.RunProcess`, which starts the selected roles in another package.
  Applications B, C and D start their processes through `go-service`'s platform,
  which owns signal handling, startup order and shutdown for every component
  registered with it.
- Application E drains through its lifecycle coordinator
  (`internal/platform/lifecycle`), application F through its bootstrap runtime,
  and application G through a runtime interface whose `Run` owns its workers.
- The consumers, relays and worker pools are started inside those
  runtimes, and how each one stops differs: a context, a `Close` that
  waits, a `Stop` that does not, or a group's `Wait`.

So the entrypoint function, and its package, contain the signal handling
and a single call into a runtime. Deciding whether that runtime drains its
workers needs an interprocedural model of start and stop ownership across
packages, including which methods block until work completes, which Glippy
does not have.

The syntactic fallback, a function that both starts goroutines with `go`
and calls `Shutdown` without any `Wait` in it, reports correct code. A
read-only search of the 10 application modules under the codebase's `apps`
and the 92 golib `go-*` modules finds four such functions, and each one
joins its goroutines through a result channel instead of a `Wait`:

- Application A's RPC benchmark `main` starts the server, a token-use worker and
  a resource monitor, then receives from all three result channels after
  `Shutdown`;
- Application E's `application.go` serves in a goroutine and receives its result
  after the lifecycle coordinator has drained the process; and
- the `go-postgres` and `go-telemetry` service examples shut the server
  down from a goroutine, and `main` returns only when `ListenAndServe`
  does.

Telling a channel join from a missing one needs the same ownership facts as
the full rule. A restriction rule that demanded a `Wait` would enforce a
code shape, not a drained shutdown, and report all four.

## Related Candidate

A Linear comment on DEVELOP-6610 added a related, decidable case: a
process that handles an interrupt but not SIGTERM never runs its graceful
shutdown on a deploy. That case is admitted as `server-ignores-sigterm`
and `interrupt-without-sigterm`, see their
[record](interrupt-without-sigterm-rule-admission-2026-12-06.md).

## Reconsider When

Glippy gains facts about which methods start goroutines and which block
until they finish, across packages, or an organization standardizes on
one lifecycle API whose registration a policy rule can check.

## Preset

None: no rule is added.

## Compatibility

Documentation only; no rule, preset or profile changes.
