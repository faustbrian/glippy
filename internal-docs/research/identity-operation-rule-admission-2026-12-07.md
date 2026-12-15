# Identity Operation Rule Admission, 2026-12-07

## Candidate

DEVELOP-6713 reopens clippy's `identity_op`, which the
[clippy catch-up review](clippy-catch-up-2026-12-03.md) never decided:
Glippy "does not mirror the lint". This record admits it as
`identity-operation`.

## Existing Coverage

`ineffective-bitwise-operation` (suspicious) reports `x | 0` and `x ^ 0`
with the zero on the right, and `x & 0`, as a likely wrong mask, following
Staticcheck SA4016. `modulo-by-one` reports `x % 1`. Nothing reported
`x + 0`, `x - 0`, `x * 1`, `x / 1`, shifts by zero, a zero on the left of
`|` and `^`, or a mask with every bit set.

## Contract

The rule reports a binary operation, not itself constant, where one operand
is written without identifiers and is the identity of the operator, so the
operation evaluates to the other operand:

- integers: `x + 0`, `0 + x`, `x - 0`, `x * 1`, `1 * x`, `x / 1`, `0 | x`,
  `0 ^ x`, `x << 0`, `x >> 0`, and `x & m` or `m & x` where `m` is `-1` on a
  signed type or has every bit of a sized unsigned type set, such as `0xff`
  on a `uint8`;
- floating-point: `x - 0`, `x * 1`, `1 * x`, and `x / 1`, which IEEE 754
  defines to return `x` exactly, including for NaN, infinities, and negative
  zero.

`x + 0` on a float is not reported, because `-0.0 + 0` is `+0.0`. A named
constant that happens to be zero or one is not reported, because its value
is a separate decision. `x | 0` and `x ^ 0` with the zero on the right are
left to `ineffective-bitwise-operation`. Complex operands, strings, and type
parameters are not reported. Masks on `int`, `uint`, and `uintptr` other
than `-1` depend on the word size and are not reported.

Positives with fixtures: every operator and side above on `int`, `uint8`
masks on both sides, the four float forms, a defined float type, a
parenthesized operand, an index expression, and a comment inside the
operation (reported, fix withheld). Near misses with fixtures: `x | 0`,
`x ^ 0`, `f + 0`, `0 + f`, `0 - x`, `1 / x`, a named zero constant,
`x * 2`, a partial `uint8` mask, an `int` mask, a constant `1 + 0`,
`s + ""`, `x % 1`, and `v + 0` on a type parameter.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports no
finding. A text search of the same trees for the literal shapes found none
outside fixtures either. One golib module did not load because of a type
error in its tests.

## Presets

Every finding is an operation that does nothing, so it is correct by the
contract, but the shape has legitimate uses: an aligned series such as
`base + 0`, `base + 1`, or one step of a shift pattern such as
`x << 0 | x << 8`, which is why Staticcheck skips shifts. The rule goes to
the opt-in restriction preset. Zero hits are not a reason to leave it
out.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and visits binary expressions. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

`remove-identity-operation` replaces the operation with the source of the
operand it keeps. It is safe: the dropped operand is a literal with no
effects, the result has the kept operand's type because the literal is
untyped, and the kept operand binds at least as tightly as the operation it
replaces. It is withheld when the operation contains a comment.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.
