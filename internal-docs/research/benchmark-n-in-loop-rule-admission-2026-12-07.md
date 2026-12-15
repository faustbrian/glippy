# Benchmark N In Loop Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `benchmark-n-in-loop`, row B39: the [expert guidance
survey](go-expert-guidance-2026-12-04.md) note that "`b.Loop()` must not
be mixed with a `b.N` counter" (go-skills' `go/references/testing.md`).
The survey found 9 test functions that read `b.N` beside `b.Loop()`; the
sampled ones read it after the loop for `ReportMetric`, which is
legitimate, so this rule takes the narrow form: `b.N` read inside the
loop.

## Existing Coverage

`benchmark-n-assignment` reports assignments to `b.N`, Staticcheck's
SA3001. Nothing reports reads, and the modernize `bloop` analyzer converts
`b.N` loops but does not report mixed use.

## Contract

The testing package documents that a benchmark should use `b.Loop` or a
loop to `b.N`, not both, and that `b.N` holds the total iterations after
`Loop` returns false. The rule finds a `for` statement whose whole
condition is `b.Loop()` on a `*testing.B` variable, with no init or post
statement, the form the compiler recognizes, and reports each `b.N` of the
same variable in the loop body, nested function literals included, except
deferred function literals and cleanup callbacks registered in the loop,
which run after it. The arguments of a deferred call are evaluated in the
loop and are reported. The finding underlines `b.N` and labels the loop
condition.

Positives with fixtures: `b.N` as a call argument, inside a function
literal in the loop, and as the argument of a deferred call. Near misses
with fixtures: a deferred function literal, a cleanup callback passed
directly and through a variable, `b.N` after the loop, a classic `b.N`
loop, an outer benchmark's `b.N` inside a sub-benchmark's loop, a
condition that combines `b.Loop()` with another test, calls with
arguments, plain function calls, an infinite loop, a `Loop` method of
another type, a parenthesized receiver, and `b.N` before the loop.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports no findings.

## Presets

The testing package documents that `b.N` holds the iteration total only
after `Loop` returns false and that a benchmark should not mix the two
forms, so every reported read uses a value that does not mean what the
code needs. The rule reports only reads inside the loop body, not the
legitimate read after it, and the run found no correct code it reports.
That makes it a soundly preventive check, so it goes to the suspicious
preset rather than restriction.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits `for` statements. It skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None: the intended value depends on what the code computes.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
