# Goroutine Fan-Out Guidance Change, 2026-12-04

## Change

The `lifecycle/unbounded-goroutine-fanout` policy rule told users to "use a
fixed worker pool, a proven bounded semaphore, or synchronous per-iteration
completion", and its example replaced a spawn per item with
`for range 8 { go worker(jobs) }`. DEVELOP-6422 adopts the opposite
preference from spf13's
[go-skills](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md):
start one goroutine per item under a bound, and don't use static worker
pools. The [static-worker-pool record](static-worker-pool-rule-admission-2026-12-04.md)
admits the rule that reports such pools.

The policy rule now recommends starting one goroutine per item under a
bound, with `errgroup.Group` and `SetLimit` or a buffered-channel semaphore,
or completing each iteration synchronously. Its example bounds the spawn
with `errgroup.Group` and `SetLimit`, the form go-skills names and
`static-worker-pool` suggests. Its overlap note says that a fixed pool
started by a loop whose constant bound is within `max-static` is not
reported by this rule, that enabling `static-worker-pool`, which reports
pools started by integer or counting loops, keeps such pools from counting
as compliant, and that a pool sized at run time or above `max-static` is
reported by both rules.

## Why The Analyzer Is Unchanged

The analyzer is a byte-for-byte port of go-analysis v1.4.0, checked by the
upstream provenance test, so Glippy overrides the remediation text in its
own policy adapter instead of editing the port. The analyzer's bound check
is also right as it stands: a constant-bounded loop does bound concurrency.
Making it report constant-bounded pools would add a second diagnostic on
the same `go` statement whenever `static-worker-pool` is enabled, so those
pools are left to the rule that owns the shape. Pools sized at run time
already get both diagnostics, as the overlap note says.

## Evidence

A test runs the documented incorrect example through the analyzer with
`max-static` 8 and checks that it is reported, and checks that the correct
example starts no goroutine with a `go` statement and uses `SetLimit`. It also pins the new remediation, the
`static-worker-pool` reference, and the absence of the old fixed-pool
advice. Diagnostics do not change, so a hit run would match the one before
the change.

## Compatibility

Only documentation and the rule's example change. No diagnostic, preset,
or configuration key changes, so it is a patch-level change.
