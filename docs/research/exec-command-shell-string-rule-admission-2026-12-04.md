# Exec Command Shell String Rule Admission, 2026-12-04

## Defect

`exec.Command` runs the program its first argument names, without a shell.
A whole command line there names a program that does not exist:

```go
exec.Command("git status") // looks for a program called "git status"
```

Staticcheck reports this as SA1005. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks `exec.Command` arguments; `exec-pipe-run` covers pipe
ordering only.

## Contract

The rule reports a constant program name passed to `exec.Command` or
`exec.CommandContext` that contains a space and neither a slash nor a
backslash.

## Near Misses

These do not report, and each has a fixture: `"ls"`, Windows and Unix
paths with spaces, `exec.CommandContext(ctx, "git")`, non-constant names,
and `exec.LookPath`.

## Parity With Staticcheck

On Staticcheck's SA1005 fixture the rule reports exactly Staticcheck's
positives. It also checks `exec.CommandContext`, which Staticcheck does not;
the same name has the same meaning there.

## Fix

No fix is offered. The intended value is a program decision.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The mistake is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the constant value. It visits
call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
The rule guards against a rare but certain mistake rather than an existing
backlog. Each call costs a callee lookup and, only for a constant argument,
one standard-library parse. The focused benchmark for the six constant
argument rules is `BenchmarkConstantArgumentRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
