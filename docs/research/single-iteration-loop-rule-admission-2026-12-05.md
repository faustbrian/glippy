# Single Iteration Loop Rule Admission, 2026-12-05

## Defect

A loop whose body ends in an unconditional `break` or `return` runs at most
once. When the body also branches, the exit was usually meant to sit inside
one of the branches, or the loop was meant to be an `if`.

Staticcheck reports this as SA4004. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports it. `unreachable-code` reports statements after an
exit, not a loop that cannot repeat, and `ineffective-break` reports breaks
that only leave a switch or select.

## Contract

For a `for` loop, or a `range` loop over a slice, array, pointer to array,
string, integer or channel (for a type parameter, every type in its type set),
the rule reports a `break` or `return` that sits directly in the loop body,
when the body has at least two statements and one of them is an `if`, `for`,
`range`, `switch` or `select`. A `break` counts when it is unlabeled or
labeled for this loop. Any `goto` in the loop, an unlabeled `continue`
anywhere in it, or a `continue` labeled for this loop prevents the report.

## Near Misses

These do not report, and each has a fixture: a body with one statement; a body
with no branching statement; a break labeled for an outer loop; a range over a
map or a function iterator, including generic ones; a type switch as the only
branching statement; a `goto` in a nested function literal; a `continue`
anywhere in the loop; and a loop that ends in `continue`.

## Parity With Staticcheck

On Staticcheck's two SA4004 fixtures the rule reports exactly Staticcheck's
five exits. Staticcheck does not look at loops nested in a loop it skips; the
rule judges every loop on its own, so it can report a nested loop Staticcheck
does not, and a fixture shows one. For a type parameter, every type named in
its constraint's unions counts, even one its other terms exclude, so a few
intersecting constraints that Staticcheck reports are not reported.

## Preset

The rule joins the `suspicious` preset with the categories named below. Adding
a rule to the default preset is an adoption-affecting change under the
compatibility policy, so like the other Staticcheck ports it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted in a separate, announced change.

Categories: correctness and suspicious.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to resolve labels and range types. It visits
for and range statements, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether the exit belongs in a branch or the loop should be an `if` is a
program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each loop costs one pass over its body; labels are collected once per file.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
