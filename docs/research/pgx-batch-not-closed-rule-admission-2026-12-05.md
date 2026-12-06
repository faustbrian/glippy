# `pgx-batch-not-closed` Rule Admission, 2026-12-05

## Decision

Admit `pgx-batch-not-closed` to the default `correctness` preset at
warning severity. The rule tracks a locally acquired `pgx.BatchResults`,
from `SendBatch` on `pgx.Conn`, `pgx.Tx`, `pgxpool.Pool` or
`pgxpool.Conn`, or from any call returning that type, and reports when a
normally returning path reaches neither `Close` nor an ownership
hand-off. It reuses the obligation engine of `pgx-rows-not-closed` and
`pgx-conn-not-released`. Generated files and ill-typed packages are
excluded, and no fix is offered.

`resource-not-closed` would also see `BatchResults`, because its `Close`
returns an error, but only in the opt-in `suspicious` preset and without
the pgx hand-offs. It now excludes `pgx.BatchResults` so that enabling
both rules reports one finding, the same way it defers tar, gzip and
multipart writers to `writer-not-finalized`.

## Defect And Sources

The pgx v5 `BatchResults` documentation says `Close` must be called
before the underlying connection can be used again and that it reads
any results not yet read. Until then the connection is busy: the next
query on a `pgx.Conn` or `pgx.Tx` fails with "conn busy", and a pool
connection is never returned, so the pool slowly fills with unusable
connections.

## Fixture

`internal/rulecatalog/pgx_batch_test.go` uses a stub pgx v5 module.
Positives cover results from `pgxpool.Pool.SendBatch` never closed,
results from `pgx.Tx.SendBatch` closed only on the success path,
results from `pgx.Conn.SendBatch` passed to a selected helper that only
borrows them, and results from `pgxpool.Conn.SendBatch` never closed. Near misses
cover `defer results.Close()`, a selected helper that closes the
results, and returning the results. The same fixture pins that
`resource-not-closed` no longer reports them.

## False-Positive Boundary

As for the other pgx resource rules, results stored in a field or
captured by a closure transfer ownership and are not followed, which
favors missed leaks over noise.

## Hit Run

A read-only run with this rule and `pgx-batch-result-count` enabled, on an
otherwise empty preset set, covered all 10 modules in the private application
monorepo at `ae64a43e27` and all 92 `~/Developer/golib` `go-*` modules. Every
module loaded. Nine non-test files in applications A and B call `SendBatch`; no
golib module does. The run reported no findings: each result set is closed on
every path.

## Preset

`correctness`, alongside the other pgx resource rules.

## Compatibility

A new rule in the default `correctness` preset; it ships in a minor
release, never a patch. Code that reports adds `defer results.Close()`
after `SendBatch`. Removing `pgx.BatchResults` from `resource-not-closed`
drops findings from that opt-in rule, which is also a minor-release
change.

## Cost

One candidate pass and the shared obligation walk per `SendBatch`. No
SSA.
