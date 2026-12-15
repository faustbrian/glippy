# Default Case Position Rule Admission, 2026-12-05

## Convention

A reader looks for a switch's default case at the start or the end. In the
middle it is easy to miss, and the cases after it look unreachable even though
Go tries every case before the default:

```go
switch x {
case 1:
	one()
default: // reads as if case 2 can never run
	other()
case 2:
	two()
}
```

Staticcheck reports this as ST1015. This is part of the
[Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule checks where the default case sits, and `go vet` accepts any
order.

## Contract

The rule reports the `default:` of an expression switch, with or without a
tag, when it is neither the first nor the last clause, unless the clause
before it or the default clause itself ends in `fallthrough` (empty
statements after the `fallthrough` are ignored), because moving it would
change control flow. Type switches are not checked, as in Staticcheck.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's tests:
switches without a default, a default that is the only, first, or last
clause, a default reached by or leaving through `fallthrough`, and type
switches. Nested switches with their own `fallthrough` do not hide an outer
misplaced default.

## Parity With Staticcheck

On the fixture, Staticcheck v0.8.1 and the rule report the same four default
clauses.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only and visits switch statements. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: moving a clause also moves the comments around it, and
where they belong is a judgment call.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo, the 139
golib modules and Glippy itself found no reports, so the rule is preventive. Each switch costs
one pass over its clauses.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
