# Negative Modulo Index Rule Admission, 2026-12-05

## Defect

Go's remainder keeps the sign of the dividend, so `-7 % 3` is `-1`, and
`items[x%len(items)]` panics when `x` is negative. Offsets, differences and
counters reach indexes this way. The candidate came from DEVELOP-6616.

## Sources

The Go specification on arithmetic operators ("the result of the remainder
operation has the same sign as the dividend") and on index expressions.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports a remainder
index with a possibly negative dividend.

## Contract

Within one top-level function, the rule reports an index of a non-map value,
or a slice bound, that is `x % n` where `x` has a signed integer type and is
not known to be non-negative. Known non-negative values are non-negative
constants, `len` and `cap` results, range loop indexes, conversions of an
unsigned value that cannot reach the sign bit on both 32-bit and 64-bit
platforms, counting a constant right shift or mask of the operand, plain
local variables only ever set to such values, incremented or increased by
them, and variables the function compares before the index. A conversion of
an unsigned value that reaches the sign bit on every platform is left to
`wrapped-unsigned-modulo-index`, so the two rules never report the same
site.

## Near Misses

Each has a fixture: a conversion of `uint16`, `int(wide>>33)` and
`int(wide&0x7fffffff)`, a `len` dividend, a constant dividend, a range loop
sum, an incremented counter, a variable compared first, an unsigned
remainder and a map key. `int(uint32(x))`, `int(wide>>1)` and
`int(wide&0xffffffff)` are reported, because each can be negative on 32-bit
platforms.

## Noise

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 14 sites, 8 of them in tests, all ring or
rotation indexes advanced from zero. None of the 6 production sites can be
negative:

- `go-rabbitmq-queues/consumer.go` and `go-semaphore/observation.go`: ring
  buffer positions, head plus count, kept non-negative by the type's
  invariants;
- `go-password/passwordtest/passwordtest.go`: an offset field that only
  grows;
- `mono/apps/ship/.../waybill/application/pool.go`: a loop index advanced by
  a tuple assignment;
- `go-barcode/ean/ean.go` and `go-barcode/upc/upc.go`: values computed from
  two validated digits.

Each depends on struct invariants, tuple assignments or validation in
another function, which a function-local rule cannot see.

## Preset

The rule was first rejected as noise. Under the rule admission policy a
correct but noisy rule is admitted into the opt-in `restriction` preset for
code that wants every remainder index proven non-negative where it is used.
The narrow form that is almost always a defect, a converted unsigned value
that reaches the sign bit, is admitted separately into `suspicious` as
`wrapped-unsigned-modulo-index`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for signedness, sizes and variable identity. It reads
whole files, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. What a negative value should map to is a program decision.
