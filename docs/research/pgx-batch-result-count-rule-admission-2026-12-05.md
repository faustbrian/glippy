# `pgx-batch-result-count` Rule Admission, 2026-12-05

## Decision

Admit `pgx-batch-result-count` to the default `correctness` preset at
warning severity. The rule reports a `pgx.Batch` declared in a function
with a fixed number of `Queue` calls, sent with `SendBatch`, whose
results are read with `Exec`, `Query` or `QueryRow` a different fixed
number of times in the same function. It reports at the `SendBatch`
call. Reading fewer results than were queued is reported only when no
`Close` call on the results has its error used. Generated files and
ill-typed packages are excluded, and no fix is offered.

## Defect And Sources

pgx v5 returns one result per queued statement, in queue order. Reading
fewer results than were queued leaves the errors of the remaining
statements to `Close`, whose error is often discarded with `_ =` or a
plain `defer`. Reading more results than were queued returns an error
that names no statement. Either way, an error is attributed to the
wrong statement or lost. `BatchResults.Close` reads every unread result
and returns the first error, so code that reads fewer results and then
returns or checks the error of `Close`, such as `return results.Close()`
after queuing several inserts, loses nothing and is not reported.

## Contract

Counts are compared only when both are known. The batch must be a
variable declared once in the function, as `var b pgx.Batch`, an
element-free `pgx.Batch{}` or `&pgx.Batch{}` literal, or
`new(pgx.Batch)`, never assigned again, and passed to `SendBatch`
directly or by address; the results must be assigned to a local
variable. A batch built by a helper or from a `QueuedQueries` literal
holds statements the function cannot count, so it is skipped. Every
`Queue` call must be an expression statement, so a `QueuedQuery` used
for a callback, which `Close` consumes, skips the batch. Every read and
every `Queue` call must be outside loops, function literals, the body
or `else` of an `if` statement, and `switch` or `select` cases, so each
runs exactly once; the init and condition of an `if` count, which keeps
`if _, err := results.Exec(); err != nil` counted. A `Close` whose error
is returned, compared or assigned to anything but the blank identifier,
including inside a deferred function literal, counts as checked;
`defer results.Close()`, `results.Close()` as a statement and
`_ = results.Close()` do not. Otherwise the batch may appear only in
`Queue` calls and in a `SendBatch` call that produced counted results,
and the results only in `Close` calls and nil comparisons. Any other
use skips the function's batch.

## Fixture

`internal/rulecatalog/pgx_batch_test.go` covers two queues and one read,
one queue and two reads on a by-value batch, one queue and two reads
behind a nil check, two queues closed with `_ = results.Close()`, and a
`new(pgx.Batch)` with two queues and one read as positives. Near misses cover matched `Exec` and `Query` reads, queues in
a loop, queued callbacks, results passed to a helper, a batch received
as a parameter, a read inside a function literal, a batch returned to
the caller, fewer reads with `return results.Close()`, with a checked
`Close` in an `if` init and with a deferred literal that assigns the
`Close` error, reads in both branches of an `if`/`else`, reads in
`switch` cases, a `Queue` call inside an `if`, a batch built by a
helper, a batch built from a `QueuedQueries` literal, a batch reassigned
after its declaration, and a batch also handed to an unrelated method
named `SendBatch`.

## False-Positive Boundary

Only calls that run exactly once on the straight-line path are counted;
any `Queue` or read under a branch, case, loop or literal skips the
batch, and fewer reads are accepted whenever a `Close` error is used.
The remaining reports are batches whose statement errors are either
read out of order or dropped, so each is a real defect. Early returns
between reads are not a mismatch: the reads that are skipped belong to a
path that already returns an error.

## Hit Run

A read-only run with this rule and `pgx-batch-not-closed` enabled, on an
otherwise empty preset set, covered all 10 modules under the private application
monorepo at `ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules. Every
module loaded, and the run reported no findings. The only `SendBatch` callers
are nine non-test files in the private application monorepo's applications A and
B. Most of their batches are built in loops, which the rule skips. By
inspection, application B's fixed-size snapshot batches, such as the insert
batch in `canonical_tracking_event_snapshot.go`, queue one statement, compare
the results with nil and read one result, so they are counted and match.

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
