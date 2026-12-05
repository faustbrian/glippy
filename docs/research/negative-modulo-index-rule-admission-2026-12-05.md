# Negative Modulo Index Rule Admission, 2026-12-05

## Decision

Rejected. None of the reports in the corpus was a defect, and telling the
safe cases apart needs value-range facts Glippy does not compute.

## Candidate

Go's remainder keeps the sign of the dividend, so `items[x%len(items)]`
panics when `x` is negative. The candidate from DEVELOP-6616 reports an index
or slice bound `x % n` where `x` has a signed integer type and is not proven
non-negative.

## Sources

The Go specification on arithmetic operators ("the result of the remainder
operation has the same sign as the dividend").

## Prototype

A types-tier prototype treated as non-negative: constants, `len` and `cap`
results, conversions from a narrower unsigned type, range loop indexes,
variables only ever set to such values, incremented or increased by such
values, and variables the function compares before the index. Anything else
was reported.

## Evidence

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 14 sites, 8 of them in tests. The 6 production
sites were:

- `go-rabbitmq-queues/consumer.go` and `go-semaphore/observation.go`: ring
  buffer positions, head plus count, kept non-negative by the type's
  invariants;
- `go-password/passwordtest/passwordtest.go`: an offset field that only
  grows;
- `mono/apps/ship/.../waybill/application/pool.go`: a loop index advanced by
  a tuple assignment;
- `go-barcode/ean/ean.go` and `go-barcode/upc/upc.go`: values computed from
  two validated digits.

None can be negative. All six depend on struct invariants, tuple
assignments or validation in another function, which a function-local rule
cannot see, and the true defect shape, a hash or offset converted to a signed
type, did not occur.

## Recommendation

Revisit when Glippy has SSA value-range facts that can prove non-negativity
across fields and tuple assignments; until then a rule would be noise.
