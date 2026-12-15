# Duplicate Switch Case Rule Admission, 2026-12-12

## Defect

A switch compares its tag with the case expressions in order and runs the
first case that matches. When a case expression repeats an earlier one,
the later case can never match:

```go
switch status {
case cfg.active:
	serve()
case cfg.active: // copied, never matches
	retire()
}
```

The compiler rejects repeated integer, float and string constants but not
repeated boolean constants, variables, field selections, index
expressions, or conditions such as `case x > y` in a switch without a
tag.

gocritic reports this as `dupCase`, one of its default checks, which the
external application codebase ran through golangci-lint before it switched
to Glippy. That switch documented the check as dropped. Part of
DEVELOP-6738.

Deliberate differences from gocritic v0.15.0's `dupCase`, which compares
every case expression and also repeated `select` clauses: a case with a
call, receive or address operation is not compared, since two
evaluations can differ, a repetition separated from its first occurrence
by such a case is not compared, since that case may change what it reads,
each repeated expression is reported once rather than at every
repetition, and `select` is not checked, since both of two
identical communication clauses can be chosen, so neither is dead. The
select form is filed as a separate candidate, DEVELOP-7356.

The race-free program the Go memory model assumes is part of the
argument below: another goroutine writing a case operand between two
case evaluations is a data race.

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
constants, a default case, a type switch, a select statement, a
suppressed repetition and a generated file.

Positive fixtures cover a repeated variable in the same and in later
clauses, a repeated condition in a switch without a tag, a repeated index
expression in a list, a parenthesized repetition in a switch with an
initializer, a repetition among the cases after a call, and a repeated
case that a `fallthrough` still reaches. In that last shape the body
runs, but the case expression still never matches.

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

A read-only run over 248 Golib modules and the nine modules of the external
application codebase, apart from two applications under rework, reports
nothing.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
