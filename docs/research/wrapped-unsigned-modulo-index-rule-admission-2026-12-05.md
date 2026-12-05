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
both 32-bit and 64-bit platforms, counting a constant right shift or mask of
the operand, or a plain local variable assigned exactly once from such a
conversion and not compared before the index.

## Near Misses

Each has a fixture: a narrower unsigned operand, an operand shifted or
masked below the sign bit on every platform, an operand that reaches the
sign bit only on 32-bit platforms, a constant, a variable compared before
the index, and an unsigned remainder.

## False-Positive Boundary

The rule does not know whether the unsigned value's top bit is ever set. A
hash, a random value or a decoded 64-bit word sets it for half of its
inputs; a counter converted this way would need to pass 2^63 first. Such a
counter is better kept signed, so a report there is still worth a change.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, so the rule is preventive.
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
