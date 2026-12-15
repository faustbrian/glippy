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
or a slice bound, that is `x % n` where `x` has a signed integer type, or a
type parameter whose core type is one, and is not known to be non-negative.
Known non-negative values are:

- non-negative constants, and `len` and `cap` results;
- the key of a range over a slice, array, array pointer, string or integer;
  range values, map keys, channel receives and iterator keys do not count;
- the canonical `(x % n + n)` with `n` non-negative, a remainder or right
  shift of a non-negative value, and a mask with a non-negative side, such
  as `x & 0xff`;
- a signed conversion to the same or a wider width, on every platform, of a
  non-negative value;
- a conversion of an unsigned value that cannot reach the sign bit on both
  32-bit and 64-bit platforms, after an inner narrower unsigned conversion,
  a constant right shift, mask, remainder or quotient, a remainder by a
  converted length, or the definition of an unsigned local defined once
  narrows it;
- a plain local variable declared in the function body, with at least one
  `:=`, `var` or `=` assignment, and only ever set to such values,
  incremented or increased by them; parameters, named results and package
  variables never count, even when only incremented;
- a variable the function compares before the index.

A conversion of an unsigned value that reaches the sign bit on every
platform is left to `wrapped-unsigned-modulo-index`, so the two rules never
report the same site. One that reaches it on 32-bit platforms only, such as
`int(h.Sum32())` or `int(uintptr(p))`, whose pointer keeps the top bit clear
on 64-bit platforms, is reported here.

## Near Misses

Each has a fixture: a conversion of `uint16`, `int(wide>>33)`,
`int(wide&0x7fffffff)`, `int(uint64(uint16(wide)))`, `int(wide%1000)`,
`int(wide/(1<<33))` and `int(wide%uint64(len(items)))`, a `len` dividend, a
constant dividend, a range loop key sum, an incremented local, a parameter
compared first, the canonical `(offset%len(items)+len(items))%len(items)`,
masks of signed values, an unsigned remainder and a map key. Reported
fixtures cover range values and map keys, an incremented parameter, swapped
and self-assigned parameters, which once recursed without bound,
`int(uint32(x))`, `int(h.Sum32())`, `int(uintptr(p))`, `int(wide>>1)`,
`int(wide&0xffffffff)` and a wrapped local reassigned by a swap. The locals
`slot := h.Sum64() % 1024` and `hi := h.Sum64() >> 33` are near misses for
both rules.

## Noise

The latest read-only run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and
reported 15 sites, 9 of them in tests, all ring or rotation indexes
advanced from zero; an earlier run over the 12 application monorepo
modules, the 139 top-level golib modules and Glippy reported 14. The
production sites are the same 6 in both runs, and none can be negative:

- `go-rabbitmq-queues/consumer.go` and `go-semaphore/observation.go`: ring
  buffer positions, head plus count, kept non-negative by the type's
  invariants;
- `go-password/passwordtest/passwordtest.go`: an offset field that only
  grows;
- `.../waybill/application/pool.go` in an application: a loop index advanced by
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
