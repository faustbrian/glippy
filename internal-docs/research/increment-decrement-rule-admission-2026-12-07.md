# Increment Decrement Rule Admission, 2026-12-07

## Convention

Go has increment and decrement statements, and the Go specification
defines `x++` as `x += 1` and `x--` as `x -= 1`. Code Review Comments
and revive's `increment-decrement` rule ask for the shorter form:

```go
count += 1 // should be count++
```

The golangci-lint overlays of the external application codebase enable
revive's default rule set, which includes `increment-decrement`. This is
part of closing the revive gaps for DEVELOP-6747.

## Existing Coverage

No Glippy rule reports it. `self-assignment` and the arithmetic rules
look at other shapes.

## Contract

The syntax rule reports an assignment statement with one left-hand
operand, the `+=` or `-=` operator, and the decimal literal `1` as its
only right-hand value, with "should replace x += 1 with x++" and a help
line naming the replacement. This is exactly revive's check: revive
matches the literal text `1`, so `0x1`, `1.0`, and constants equal to
one are not reported. The operand may be any expression, such as a map
index or a dereference.

## Near Misses

The catalog fixture reports `+=` and `-=` on a local, a map element, a
dereference, a three-clause loop's post statement, and a float, and a
statement with a comment inside. It does not report `+= 2`, `+= 0x1`,
`+= one` for a constant, `*= 1`, `x = x + 1`, a tuple assignment, `x++`,
`+= 1.0`, or string concatenation.

## Fix

A safe fix replaces the statement with the operand text and `++` or
`--`. The specification defines the two forms as the same operation, so
the operand is evaluated once either way. The fix is withheld when a
comment sits inside the statement.

## Preset

`style`, as the ticket decides. The rule reports a spelling, not a defect,
and has a safe fix, which is what the style preset holds. It found nothing
to report, so it is not noisy enough for `restriction`.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on assignment statements. It skips generated files,
supports Go 1.25 and later, and honours ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules found no
`x += 1` or `x -= 1` statements, so the rule is preventive. Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
Each assignment costs one look at its operator and right-hand side.

## Compatibility

A new rule in the `style` preset. The curated strict and pedantic
profiles, which enable `style`, now include it, and it adds findings only
for projects that select those profiles or the rule. It ships in a minor
release.
