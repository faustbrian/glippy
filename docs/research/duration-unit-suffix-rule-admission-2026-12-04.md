# Duration Unit Suffix Rule Admission, 2026-12-04

## Convention

A `time.Duration` carries its unit. A name such as `timeoutSecs` suggests a
plain number of seconds and invites `time.Duration(timeoutSecs) * time.Second`,
which multiplies the unit twice.

Staticcheck reports this as ST1011. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks duration names.

## Contract

The rule reports a newly declared variable, constant, struct field,
parameter, or result of type `time.Duration` or `*time.Duration` whose name
ends in one of Staticcheck's unit suffixes: `Sec`, `Secs`, `Seconds`, `Msec`,
`Msecs`, `Milli`, `Millis`, `Milliseconds`, `Usec`, `Usecs`, `Microseconds`,
`MS`, or `Ms`.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests:
integer fields with a suffix, durations without one, and names reused by `:=`
rather than declared.

## Parity With Staticcheck

On Staticcheck's ST1011 fixture the rule reports exactly Staticcheck's positives.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `time.Duration`. It visits value specifications, field lists, and short variable declarations. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered: renaming needs every reference updated.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local dependencies are out of
step (`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the
three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkStaticcheckStyleRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
