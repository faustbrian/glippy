# Duplicate Build Constraint Rule Admission, 2026-12-05

## Defect

In a file without a `//go:build` line, every legacy `// +build` line in the
header must hold for the file to build, and the terms on one line are
alternatives. A line whose terms repeat an earlier line adds nothing:

```go
// +build linux darwin
// +build darwin linux

package sample
```

The repetition usually comes from a merge or a copy that was meant to state a
different constraint, so the file may build in more configurations than its
author intended. When the file also has a `//go:build` line, the go command
follows that line and the `// +build` lines are stale copies, so a repeat
there is noise that hides what the copies were meant to say. This ports Staticcheck's SA4019 for DEVELOP-6525.

## Existing Coverage

`invalid-build-constraint`, in the default `correctness` preset, adapts the
standard buildtag analyzer. It reports malformed and misplaced constraints
and `// +build` lines that disagree with the `//go:build` line, but it
accepts `// +build` lines that repeat each other while the file has no
`//go:build` line, and it accepts the reordered pair in Staticcheck's own
test data, which also carries a matching `//go:build` line. A repeated
`//go:build` line is already a build error.

## Contract

The rule reads the line comments before the package clause and before the
package doc comment, as Staticcheck's preamble does. A comment counts when
the go command's `constraint.IsPlusBuild` accepts it: `//`, any whitespace,
`+build`, and then whitespace and terms or nothing. Two such lines repeat
when their sorted term lists are equal, so a repeated bare `// +build`, which
never builds, is reported too. Staticcheck accepts only `//` and at most one
space before `+build `, so it misses repeats such as `//\t+build linux`. Each line that
repeats an earlier one is reported once, at that line, naming the earlier
line. Staticcheck reports the file once per repeating pair; the trigger set is
the same, only the count and position differ.

## Near Misses

These do not report, and each has a fixture: different terms, a subset such
as `linux darwin` followed by `linux`, the comma forms `linux,amd64` and
`amd64,linux`, and `linux linux` beside `linux`, which Staticcheck also treats
as different, `+build` text in a
block comment, which the go command ignores, `// +buildlinux`, a single bare
`// +build`, a `//go:build` line next to one matching `// +build` line, a
`// +build` line inside the package doc comment, and one after the package
clause. The positive fixtures are Staticcheck's SA4019 test data, a line
written as `//+build`, tab-separated forms, a repeated bare `// +build`, and
repeats spread over separate comment groups.

## False-Positive Boundary

A report is a textual proof: the repeated line constrains nothing the earlier
line does not. The rule never evaluates build tags and never reads
`//go:build`.

## Preset

A repeated line is redundant rather than wrong on its own, but it often hides
the constraint that was meant, so the rule joins the opt-in `suspicious`
preset with the correctness and maintainability categories.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-tier and file-local. It skips generated files, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered, because the repeated line may have been meant to state a
different constraint.

## Frequency, Cost, And Dogfood

A read-only run of the rule and of Staticcheck SA4019 over the applications
under the monorepo's `apps` directory and every `golib` module found no hits.
A text scan of all 18,238 Go files there, including files outside the host
build, found one `// +build` line in total, in Glippy's own directive corpus,
so the rule is preventive.

The rule does constant work per header comment. The focused benchmark is
`BenchmarkDuplicateBuildConstraintSyntax`.

## Compatibility

This is a new opt-in rule in the suspicious preset and changes no existing
rule.
