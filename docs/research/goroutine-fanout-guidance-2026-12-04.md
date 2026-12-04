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
with a buffered-channel permit, the form the analyzer already accepts. Its
overlap note says that a fixed pool started by a constant-bounded loop is
within `max-static`, so this rule does not report it, and that enabling
`static-worker-pool` keeps such pools from counting as compliant.

## Why The Analyzer Is Unchanged

The analyzer is a byte-for-byte port of go-analysis v1.4.0, checked by the
upstream provenance test, so Glippy overrides the remediation text in its
own policy adapter instead of editing the port. The analyzer's bound check
is also right as it stands: a constant-bounded loop does bound concurrency.
Making it report fixed pools would duplicate `static-worker-pool` on the
same `go` statement, so the pool is reported once, by the rule that owns
the shape.

## Evidence

A test runs the documented correct and incorrect examples through the
analyzer with `max-static` 8: the spawn per item is reported and the
semaphore-bounded spawn is not. It also pins the new remediation, the
`static-worker-pool` reference, and the absence of the old fixed-pool
advice. Diagnostics do not change, so a hit run would match the one before
the change.

## Compatibility

Only documentation and the rule's example change. No diagnostic, preset,
or configuration key changes, so it is a patch-level change.
