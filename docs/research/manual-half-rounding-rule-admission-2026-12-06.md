# Manual Half Rounding Rule Admission, 2026-12-06

## Defect

Converting a float to an integer truncates toward zero
([Go spec, conversions between numeric types](https://go.dev/ref/spec#Conversions)).
Rounding written as

```go
cents := int64(amount*100 + 0.5)
```

rounds half up only when `amount` is non-negative. For a negative amount it
rounds -2.7 to -2 and -2.5 to -2, because -2.2 and -2.0 truncate toward
zero. Percentage, weight and amount calculations that meet refunds, credits
or corrections then come out one unit off. `int64(x - 0.5)` has the mirror
problem: it rounds 2.7 to 2 and 2.4 to 1, so it is wrong for positive `x`
from 0.5 up; below 0.5 it truncates to 0, which is correct. DEVELOP-6608 lists the case as a second candidate next to narrowing
integer conversions.

## Existing Coverage

`pointless-integer-rounding` reports `math.Round` and similar calls on
values that are already integers. No Glippy rule, `go vet` check,
Staticcheck check or gosec check reports rounding written as an offset and
a conversion.

## Contract

The rule reports a conversion `T(e + 0.5)`, `T(0.5 + e)` or `T(e - 0.5)`,
where `T` is an integer type, `e` is a float expression and `0.5` is a
constant, written as a literal or a named constant. A sum with `+ 0.5` is
not reported when `e` is known to be non-negative: a non-negative constant,
a conversion of an unsigned integer, of `len` or of `cap`, or a call to
`math.Abs`, `math.Sqrt`, `math.Exp` or `math.Hypot`. Either form is not
reported inside an `if` that compares `e` with zero so that the sign is
right: the body of `e >= 0` or `e > 0`, or the `else` of `e < 0` or
`e <= 0`, for `+ 0.5`, and the mirror checks for `- 0.5`. This is the
sign-split idiom, `if e >= 0 { int(e + 0.5) } else { int(e - 0.5) }`,
which rounds half away from zero. The check must be the whole condition or
a conjunct of `&&`, `e` must be built from names, selectors, constants
and arithmetic that refer to the same variables and fields in both places,
the branch must not assign, increment or range into any of them, nothing
in the file may take the address of one, and the conversion must not be
inside a function literal.

## Near Misses

Each has a fixture: `math.Round`, `math.Floor(x + 0.5)`, the non-negative
operands listed above, both branches of the sign-split idiom, a check
joined with `&&`, a check on a field and on a negation, a constant operand, offsets other than 0.5, a
multiplication by 0.5, a conversion to a float type, and integer
arithmetic. `math.Floor(x + 0.5)` is left alone because it rounds half
toward positive infinity for every sign, which is a consistent mode.

The positives also cover a sign check followed by an assignment, an
increment, a field assignment, a whole-struct store through a pointer or
an address taken before the conversion, an assignment after it in a loop,
a range that assigns the operand, a pointer to the operand taken before
the check, a shadowing variable, a conversion inside a function literal,
and a check on another expression.

## False-Positive Boundary

A value that the domain keeps non-negative, such as a weight, a volume or a
duration, is still reported when the rule cannot see that. Such a site
rounds correctly and needs a reasoned suppression, or `math.Round`, which
costs nothing. Rounding at exact halves differs: `math.Round(-2.5)` is -3,
while a half-up rule wants -2, so the replacement is a program decision and
no fix is offered.

## Frequency And Classification

A read-only run over the 10 application modules under the monorepo's `apps` and
the 92 golib `go-*` modules reported two sites, both in one application's
carrier adapters:

| Location | Classification |
| --- | --- |
| `booking/adapter/.../provider.go`: `rounded`, `int64(value*1000 + 0.5)` | rounds parcel weights and dimensions, which are non-negative; correct, but `math.Round` states it |
| `provider/.../booking.go`: `round`, `int64(v*factor + 0.5)` | rounds volumes computed from unsigned dimensions; correct for the same reason |

Neither is a defect. Both are general helpers whose correctness depends on
every caller passing a non-negative value, which the rule exists to
question.

## Preset

Every reported site is wrong for one sign, but code whose values never take
that sign is correct, and the corpus shows only such code. The rule is
therefore admitted to the opt-in `restriction` preset, enabled by exact ID,
with the correctness and suspicious categories. A narrower default form
would need to prove that the value can be negative, which the corpus gives
no case of.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify conversions, float operands and constant
values. It visits calls, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. `math.Round` rounds half away from zero, which differs from `+ 0.5`
at negative halves, and the intended mode is a program decision.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
