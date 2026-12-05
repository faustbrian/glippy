# Empty Spin Loop Rule Admission, 2026-12-05

## Defect

An empty `for {}` loop spins as fast as it can and keeps a CPU core busy.
An empty loop whose condition only reads variables or fields is no better:
nothing in the loop changes the condition, so it never ends or races with
another goroutine.

Staticcheck reports this as SA5002. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports it. `busy-select-loop` reports a loop around a select
with an empty default, `for-true-loop` (S1006) reports the spelling of
`for true`, and `loop-condition-unchanged` (SA4008) needs a post statement.

## Contract

The rule reports a `for` statement with an empty body and no init or post
statement when it has no condition, or when its condition calls nothing,
receives from no channel, takes no address, and is not an identifier naming a
false constant. The range covers `for` and the condition.

## Near Misses

These do not report, and each has a fixture: a condition that calls a
function, a conversion, or a function literal; a channel receive; an address
taken in the condition; `for false {}` and a false named constant, which are
debugging aids; a loop with an init or a post statement; and a loop with any
statement in its body.

## Parity With Staticcheck

On Staticcheck's SA5002 fixture the rule reports exactly Staticcheck's five
loops. Staticcheck reports a loop with a condition twice, once for the
condition and once for the spinning; the rule reports it once with both
reasons in the message. `for true {}` is also reported by `for-true-loop`,
which is about the spelling rather than the spinning. The rule also treats a call
inside a type expression in the condition, such as the length in
`for [len(arr)]int{} == x {}`, as a possible change, where Staticcheck's
side-effect check does not look inside types; such a loop is reported only by
Staticcheck.

## Preset

The rule joins the `suspicious` preset with the categories named below. Adding
a rule to the default preset is an adoption-affecting change under the
compatibility policy, so like the other Staticcheck ports it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted in a separate, announced change.

Categories: correctness and performance.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to recognize false constants. It visits for
statements, skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether to block on a channel, a sync primitive or `select {}` is a
program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each loop costs a walk over its condition.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
