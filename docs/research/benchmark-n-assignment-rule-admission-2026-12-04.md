# Benchmark N Assignment Rule Admission, 2026-12-04

## Defect

The testing package chooses `b.N` and reads it back to compute the time per
operation. Assigning to it changes the iteration count behind the
framework's back and makes the reported numbers wrong.

Staticcheck reports this as SA3001. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule reports assignments to `b.N`, and `go vet` accepts them.

## Contract

The rule reports a plain assignment with one operand on each side whose
target, looking through parentheses, is the `N` field selected from a
`*testing.B` value, including through type aliases.

## Near Misses

These do not report, and each has a fixture: `b.N += 1`, `b.N++`, a
multi-assignment, an `N` field on another type, a `testing.B` value that is
not a pointer, and reads of `b.N`.

## Parity With Staticcheck

On Staticcheck's SA3001 fixture the rule reports exactly Staticcheck's positives.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The pattern is almost always a mistake, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `*testing.B`. It visits assignments. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered: the benchmark loop needs restructuring.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each node costs a constant-time check. The focused benchmark for this batch is
`BenchmarkDeadLogicRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
