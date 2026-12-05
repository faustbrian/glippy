# Ineffective Bitwise Operation Rule Admission, 2026-12-05

## Defect

A bitwise AND, OR, or XOR with zero does nothing useful. `x & 0` is always
0, and `x | 0` and `x ^ 0` are always `x`:

```go
const (
	Read Flag = iota // 0, so flags & Read is always 0
	Write
)

mode := flags & Read
```

The usual cause is a wrong mask, or a flag constant declared as `iota`
where `1 << iota` was meant. Staticcheck reports this as SA4016. This is
part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

`bad-bit-mask` reports a masked value compared with a constant when the
comparison has a fixed outcome, including `x & 0 == 0` and `x & 0 != 1`. Its
own admission record notes that it does not cover SA4016: it says nothing
about `x | 0`, `x ^ 0`, or an `x & 0` that is not compared with a constant.
`go vet` and the compiler accept all of these.

## Contract

The rule reports a binary `&`, `|`, or `^` expression whose type is an
integer, or a type parameter whose every constraint term is an integer,
when its right operand is one of:

- an integer literal with the value 0, optionally signed and
  parenthesized, such as `0`, `0x0`, `-0`, or `(0)`;
- an identifier naming a constant of the same package with the value 0
  that is declared alone as `name = iota` (or `name T = iota`), with the
  predeclared `iota`.

The message gives the constant result, such as `x & 0 always equals 0` or
`x | b always equals x`. For an `iota` constant the help suggests
declaring it as `1 << iota`.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's or
added here: nonzero masks, identical operands such as `0 & 0`, a zero on
the left (`0 | x`), `&^`, shifts such as `x << 0`, rune literals such as
`'\x00'`, zero-valued expressions such as `(2 - 2)` and `-a`, `^0`, a
named constant declared as `= 0`, constants that repeat an `iota` group
implicitly (`c` after `b = iota`), an `iota` constant whose value is not
0, multi-name specs such as `z, w = iota, iota`, a parenthesized `(iota)`,
the bare predeclared `iota`, a constant dot-imported from another package,
a package that shadows `iota`, and non-integer operands such as `s + ""`.

## Overlap With `bad-bit-mask` And `identical-operands`

An `x & 0` that `bad-bit-mask` reports through its comparison with a
constant, such as `x & 0 == 0`, is left to that rule, so one mistake gets
one diagnostic. Its comparison and the operation are the same mistake, and
`bad-bit-mask` is in the `correctness` preset, which every built-in profile
that enables this rule also enables. An `x & 0` in an ordered comparison
such as `x & 0 > 0`, which `bad-bit-mask` does not report, and a constant
`1 & 0` on the compared side, are still reported here.

An operation whose two operands are the same, such as `0 & 0` or `b | b`
with `b = iota`, is left to `identical-operands`, which reports it at the
same range and is in the same `suspicious` preset. Staticcheck reports
both SA4000 and SA4016 there.

The rule checks whether the other rule would report the expression, not
whether it is enabled. When `bad-bit-mask` or `identical-operands` is
turned off, suppressed on that line, or not enabled, as when this rule is
enabled on its own under the `default` or `recommended` profile, these
cases are not reported at all.

## Parity With Staticcheck

On Staticcheck's SA4016 fixtures, including the generic, dot-import, and
shadowed-`iota` packages, the rule reports exactly Staticcheck's positives.
On the additional probes it reports the same positives except the `x & 0`
operands that `bad-bit-mask` reports and the identical operands that
`identical-operands` reports, where Staticcheck reports both, and a type
parameter whose constraint lists a non-integer term that a later embedded
constraint removes, such as `interface{ ~int | ~string; ~int }`.
Staticcheck intersects the constraint's terms and reports it; Glippy's
shared type-set helper counts every listed term, as
`pointless-integer-rounding` does, and does not.

Shifts are not reported, as in Staticcheck, because `x << 0` is often one
step of a pattern such as `x<<0 | x<<8 | x<<16`.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The operation is always useless and usually a wrong mask or
flag value, but adding a rule to the default preset is an
adoption-affecting change under the compatibility policy. Like the other
Staticcheck rules admitted in this queue, it starts in `suspicious`, which
the `strict` and `pedantic` profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to read constant values, operand types, and the
object an identifier names. It visits binary expressions, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Dropping the operation would keep the program's
behaviour, but the finding usually points at a wrong mask or flag value,
and removing the operation would hide that mistake.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application
monorepo at `ae64a43e27`, the 139 modules under the local `go-*`
checkouts, and Glippy itself reported nothing. Three `go-*` modules did
not load because their local dependencies are out of step
(`go-identity/oauth`, `go-identity/reference`, and `go-passkey`), so they
were not checked.

Each binary expression costs a constant-time check; only an identifier
operand with the value 0 looks up its declaration, and only a reported
operand checks the enclosing comparison. The focused benchmark is
`BenchmarkConstantArithmeticRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset, any existing rule, or the `default` or `recommended`
profiles, so it is a minor change. The `strict` and `pedantic` profiles now
include it.
