# Duplicate Switch Case Rule Admission, 2026-12-12

## Defect

A switch compares its tag with the case expressions in order and runs the
first case that matches. When a case expression repeats an earlier one,
the later case can never match:

```go
switch status {
case active:
	serve()
case active: // copied, never matches
	retire()
}
```

The compiler rejects repeated constants but not repeated variables, field
selections, index expressions, or conditions such as `case x > y` in a
switch without a tag.

gocritic reports this as `dupCase`, one of its default checks, which the
private application monorepo ran through golangci-lint before it switched
to Glippy. That switch documented the check as dropped. Part of
DEVELOP-6738.

## Existing Coverage

`duplicate-condition` reports repeated conditions in if/else-if chains,
not switch cases. `identical-branches` compares bodies, not cases.

## Contract

The rule reports a case expression of an expression switch, with or
without a tag, whose printed form after removing outer parentheses equals
an earlier case expression of the same switch, when the expression has no
call, channel receive or address operation, and when no case expression
between the two has one. Each repeated expression is reported once, at
its first repetition, with the earlier case as the related span. Type switches, which the compiler checks, and select
statements are not inspected.

Case expressions are evaluated in order until one matches, and nothing
runs between them but other case expressions, which the rule requires to
be free of calls, receives and address operations from the first
occurrence to the repetition. A repeated expression therefore has the
value it had when the earlier case failed to match, so the later case
never matches.

## Near Misses

Each has a fixture: repeated calls, repeated receives, repeated address
operations, a repetition after a case that calls a function, distinct
constants, a default case, a type switch and a select statement.

Positive fixtures cover a repeated variable in the same and in later
clauses, a repeated condition in a switch without a tag, a repeated index
expression in a list, and a parenthesized repetition in a switch with an
initializer.

## False-Positive Boundary

A reported case can never match, by the evaluation order above. It is a
copied case that was not updated or a dead duplicate; both are worth
fixing.

## Preset

The rule joins `suspicious`. It reports unreachable code as
`duplicate-condition` does, which is in `correctness`; it starts outside
the default preset so that adding it does not widen default findings,
and it can be promoted with corpus evidence.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only, reuses `duplicate-condition`'s side-effect and
fingerprint helpers, and reads only the file it reports on. It skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Whether the repeated case was meant to be another value
or should be removed is a maintainer decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the private
application monorepo, apart from two applications under rework, reports
nothing.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
