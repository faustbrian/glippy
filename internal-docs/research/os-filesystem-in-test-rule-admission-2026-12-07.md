# OS Filesystem In Test Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `os-filesystem-in-test`, row B40 in part: the [expert
guidance survey](go-expert-guidance-2026-12-04.md) item "No
`afero.NewOsFs()` in unit tests", from go-skills' `afero/SKILL.md`. The
survey found no calls.

## Existing Coverage

None.

## Contract

In a `_test.go` file the rule reports each call of
`github.com/spf13/afero.NewOsFs` and underlines the call. Fixtures use a
replaced afero module: a call in a test is reported; `afero.NewMemMapFs`,
a reference to `NewOsFs` without a call, and a call in a non-test file are
not.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports no findings; no module in the run uses
afero.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits calls. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None: tests that read fixture files from disk need them copied into the
memory file system.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
