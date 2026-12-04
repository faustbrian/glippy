# Impossible Platform Comparison Rule Admission, 2026-12-04

## Defect

A file built only for some platforms can never see `runtime.GOOS` or
`runtime.GOARCH` equal to a platform outside that set:

```go
//go:build linux

if runtime.GOOS == "windows" { // never true in this file
	useWindowsPaths()
}
```

The comparison is constant and its branch is dead, which usually means the
build constraint or the compared platform is wrong. Staticcheck reports this
as SA4032. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule relates platform comparisons to build constraints.
`impossible-comparison` covers integer ranges only, and the compiler folds
the comparison to a constant without reporting it.

## Contract

The rule reports `runtime.GOOS` or `runtime.GOARCH`, through a package
selector or a dot import, compared with `==` or `!=` to a string literal on
the right, parentheses allowed, when the value is a GOOS or GOARCH Staticcheck knows and the
file's constraint cannot hold for it. The constraint is the file's
`//go:build` line combined with its GOOS and GOARCH file-name suffix, read as
go/build reads it: cut at the first dot, without a `_test` suffix, looking
only at the last two underscore-separated parts.
Platform tags follow go/build: `darwin` covers `ios`, `linux` covers
`android`, `solaris` covers `illumos`, and `unix` covers every Unix-like
system. Every other tag may take any value, as in Staticcheck, which tries
every combination of up to ten such tags.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests or
Glippy's own: a value the constraint allows, including `android` in a
`linux` file and `darwin` in a `unix` file; a `_unix` file-name suffix, which
is not a build suffix; an unknown value such as `DomOS` or `riscv128`; a
constraint that holds when a custom tag is set; a constraint with more than
ten other tags; the literal on the left; `<`; a non-literal right side; and
comparisons of other constants.

## Parity With Staticcheck

On Staticcheck's SA4032 fixtures the rule reports exactly Staticcheck's
positives, checked under linux, windows, and plan9 builds, since each file
is only analyzed in the configurations that build it.

Reading file names as go/build does differs from Staticcheck in two places,
both to match what actually builds. A name with a dot before its suffix, such
as `api.pb_linux.go`, has no platform constraint, while Staticcheck treats it
as linux-only and can report a reachable branch. A name with four or more
parts, such as `x_linux_y_amd64.go`, is constrained only by `amd64`, while a
name such as `a_b_linux_amd64.go` is constrained by both, which Staticcheck
misses. Each has a fixture.

## False-Positive Boundary

Every report is a comparison the file's own constraints make constant. A
file that the target matrix never loads is not analyzed at all, so a
platform-specific file is only checked when Glippy runs for that platform.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. A dead platform branch is almost always a mistake, but adding a
rule to the default preset is an adoption-affecting change under the
compatibility policy. Like the other correctness-category rules admitted this
cycle, it starts in `suspicious`, which the `strict` and `pedantic` profiles
enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `runtime.GOOS` and `runtime.GOARCH`. It
visits binary expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: whether the constraint or the comparison is wrong is a
program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself,
in the default linux/amd64 configuration, reported nothing. Six `go-*`
modules did not load because their local dependencies are out of step
(`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the three
`go-scim` modules), so they were not checked.

Each binary expression costs an operator check; only platform comparisons
parse the file's constraint. The focused benchmark is
`BenchmarkImpossiblePlatformComparisonPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
