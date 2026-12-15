# Wrapped Unsigned Modulo Index Rule Admission, 2026-12-05

## Defect

Converting an unsigned value to a signed integer type of the same size keeps
its bits, so `int(hasher.Sum64())` is negative whenever the top bit is set,
which is half of all hashes. With Go's sign-keeping remainder,
`shards[int(hasher.Sum64())%len(shards)]` then panics for those inputs. This
is the narrow, low-noise form of `negative-modulo-index` from DEVELOP-6616.

## Sources

The Go specification on conversions between numeric types ("when converting
between integer types, if the value is a signed integer, it is sign
extended ... the result is truncated to fit in the result type's size") and
on arithmetic operators.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports it.
`negative-modulo-index` leaves these sites to this rule.

## Contract

Within one top-level function, the rule reports an index of a non-map value,
or a slice bound, that is `x % n` where `x` is a conversion to a signed
integer type of a non-constant unsigned value that can reach the sign bit on
both 32-bit and 64-bit platforms, or a plain local variable defined exactly
once from such a conversion with `:=` or `var` and not compared before the
index. An inner narrower unsigned conversion, a constant right shift, mask,
remainder or quotient, a remainder by a converted length, and the value of
an unsigned local defined once narrow the value; a conversion they keep below
the sign bit on some platform is left to `negative-modulo-index`. A pointer
converted to `uintptr` counts as below the sign bit on 64-bit platforms,
whose user-space addresses do not reach it, so `int(uintptr(p))` is left to
`negative-modulo-index` too. Type parameters are judged by their core type.

## Near Misses

Each has a fixture: a narrower unsigned operand, operands narrowed by
shifts, masks, remainders and quotients, `int(h.Sum32())` and other
operands that reach the sign bit only on 32-bit platforms, a constant, a
variable compared before the index, a variable reassigned by a swap, an
unsigned remainder, `int(uintptr(p))`, and locals narrowed where they are
defined, `slot := h.Sum64() % 1024` and `hi := h.Sum64() >> 33`. Positives
cover `int(wide)`, a hash defined into a local and `int64(uint64)`.

## False-Positive Boundary

The rule does not know whether the unsigned value's top bit is ever set. A
hash, a random value or a decoded 64-bit word sets it for half of its
inputs; a counter converted this way would need to pass 2^63 first. Such a
counter is better kept signed, so a report there is still worth a change.

## Frequency And Dogfood

The latest read-only run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and found no
reports, as did an earlier run over the 12 application monorepo modules,
the 139 top-level golib modules and Glippy, so the rule is preventive.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load
in that checkout because of in-progress cross-module changes.

## Preset

The rule joins the `suspicious` preset: a wrapped conversion used as a
remainder index panics on half of the inputs it is written for.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for signedness, sizes and variable identity. It reads
whole files, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Taking the remainder in the unsigned type changes which bucket each
value lands in.
