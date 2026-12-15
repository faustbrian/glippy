# Flag Outside Main Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `flag-outside-main`, row B28 in part: the [expert
guidance survey](go-expert-guidance-2026-12-04.md) row "Flags only in
`main`", from the [Google Go Style
Guide](https://google.github.io/styleguide/go/decisions#flags) and [Peter
Bourgon](https://peter.bourgon.org/go-best-practices-2016/). The survey
found no package-level flag definitions outside `main`.

## Existing Coverage

None.

## Contract

In non-test files of packages other than `main`, the rule reports
references to the flag package's top-level functions, which act on
`flag.CommandLine`, and to the variables `flag.CommandLine` and
`flag.Usage`, and underlines the qualified name. `flag.NewFlagSet` and
`flag.UnquoteUsage` are allowed. Fixtures: `flag.Bool`, `flag.Parse` and
`flag.CommandLine.Parse` in a library are reported; a flag set the package
owns, test-only flags and `TestMain`, and package `main` are not.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports no findings.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits selector expressions. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions. Test files are allowed, because test-only
flags such as `-update` go through `flag.CommandLine`.

## Fix

None: moving a flag to package main changes the library's API.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
