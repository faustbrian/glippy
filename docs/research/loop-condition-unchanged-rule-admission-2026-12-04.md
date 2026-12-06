# Loop Condition Unchanged Rule Admission, 2026-12-04

## Defect

A for loop whose post statement advances a different variable than the one
its condition tests has a condition that never changes:

```go
for i := 0; i < rows; i++ {
	for j := 0; j < cols; i++ { // j never changes; the inner loop never ends
	}
}
```

Unless the other side of the condition changes, the loop never runs, never
stops, or runs at most once when its body always leaves. It is usually a loop
header copied and not fully updated. Staticcheck reports this as SA4008. This is
part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule relates a loop's condition to its post statement, and
`go vet` accepts these loops.

## Contract

The rule reports the condition of a for loop whose init assigns one
variable, whose condition is a binary expression with that variable on the
left, and whose post statement is an increment or decrement, when SSA proves
that the value the condition reads is neither a phi nor a load: the variable
holds one value for the whole loop. This is Staticcheck's algorithm, using
the debug references of golang.org/x/tools SSA in place of Staticcheck's IR.

## Near Misses

These do not report, and each has a fixture: Staticcheck's loop whose
variable changes through a pointer; loops that advance the tested variable,
including inside the body; a loop without a post statement or with a `+=`
post; a multi-variable init; a condition whose left side is not the
variable; a variable a closure or a deferred closure captures; a variable
changed in a nested loop; a field as the loop variable; a
loop in unreachable code; range loops; and infinite loops.

## Parity With Staticcheck

On Staticcheck's SA4008 fixture the rule reports exactly Staticcheck's
positives. Loops inside function literals are checked in their own
function. Since 2026-12-06 (DEVELOP-6552), loops in the body of a
range-over-func loop are checked in the loop's yield function, as
Staticcheck checks them, and the overIterator fixture is a positive. A
loop whose body always returns, which Staticcheck documents as running at
most once, is reported, with a fixture.

## False-Positive Boundary

Every report is a loop whose condition reads one SSA value of the tested
variable for the whole loop. Only that variable is proven unchanged, as in
Staticcheck: when the other side changes, as in `for k = 0; k < n; n--`, the
loop can still end, but the post statement still advances the wrong
variable. Code that
deliberately loops until a break or return with such a condition can keep a
reasoned suppression, but `for {` states that intent better.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The pattern is almost always a mistake, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on SSA with debug references, which map the condition's
operand to its value. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: which variable the loop meant to advance is a program
decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Ten `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, the three `go-scim` modules, and the four `go-oauth-server`
modules), so they were not checked.

Each function costs one syntax walk and, per matching loop, one scan of its
debug references. The focused benchmark is
`BenchmarkLoopConditionUnchangedPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
