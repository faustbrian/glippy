# `pgx-batch-result-count` Rule Admission, 2026-12-05

## Decision

Admit `pgx-batch-result-count` to the default `correctness` preset at
warning severity. The rule reports a `pgx.Batch` declared in a function
with a fixed number of `Queue` calls, sent with `SendBatch`, whose
results are read with `Exec`, `Query` or `QueryRow` a different fixed
number of times in the same function. It reports at the `SendBatch`
call. Generated files and ill-typed packages are excluded, and no fix
is offered.

## Defect And Sources

pgx v5 returns one result per queued statement, in queue order. Reading
fewer results than were queued leaves the errors of the remaining
statements to `Close`, whose error is often discarded with `_ =` or a
plain `defer`. Reading more results than were queued returns an error
that names no statement. Either way, an error is attributed to the
wrong statement or lost.

## Contract

Counts are compared only when both are known. The batch must be a
variable declared in the function and passed to `SendBatch` directly or
by address; the results must be assigned to a local variable. Every
`Queue` call must be an expression statement, so a `QueuedQuery` used
for a callback, which `Close` consumes, skips the batch. Every read and
every `Queue` call must be outside loops and function literals, and the
batch and results may otherwise appear only in `Close` calls and nil
comparisons. Any other use skips the function's batch.

## Fixture

`internal/rulecatalog/pgx_batch_test.go` covers two queues and one read,
one queue and two reads on a by-value batch, and one queue and two reads
behind a nil check as positives. Near misses cover matched `Exec` and
`Query` reads, queues in a loop, queued callbacks, results passed to a
helper, a batch received as a parameter, a read inside a function
literal, and a batch returned to the caller.

## False-Positive Boundary

Reads are counted textually, so reads on mutually exclusive branches are
summed and can produce a false report. Code that reads results on
different branches in different numbers is rare and best restructured.

## Hit Run

A read-only run covered every module under `~/Developer/mono/apps` at
`ae64a43e27` and every `~/Developer/golib` `go-*` module, with six
modules unloadable as in earlier runs. The run reported no findings.
Most of mono's batches are built in loops, which the rule skips. By
inspection, track's fixed-size snapshot batches, such as the insert
batch in `canonical_tracking_event_snapshot.go`, queue one statement,
compare the results with nil and read one result, so they are counted
and match.

## Preset

`correctness`. The skip conditions keep the rule to batches whose counts
are certain, so a report is a real mismatch.

## Compatibility

A new rule in the default `correctness` preset; it ships in a minor
release, never a patch. Code that reports reads each queued result
before closing.

## Cost

One walk of the function body per `SendBatch` call. No CFG search or
SSA.
