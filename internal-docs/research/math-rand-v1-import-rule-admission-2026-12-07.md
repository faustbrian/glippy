# Math Rand V1 Import Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `math-rand-v1-import`, row B37: the [expert guidance
survey](go-expert-guidance-2026-12-04.md) row "`math/rand/v2` over
`math/rand`", from go-skills' `go/references/stdlib.md`. The survey
counted 1 production and 10 test imports and called the migration low
value.

## Existing Coverage

`math-rand-use` (restriction) and `math-rand-token` (suspicious) report
predictable numbers where security needs unguessable ones, in both
versions. gosec G404 does the same. None reports the version.

## Contract

The rule reports every import of `math/rand`, named or not, in any file,
tests included, and underlines the import spec. `math/rand/v2` and
`crypto/rand` are not reported. Fixtures cover a plain import, two named
imports of the package in a test file, and both near misses. Property tests that seed
`testing/quick` are a documented limitation: its `Config.Rand` takes a
`math/rand` `*Rand`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports 8 findings, all imports in golib test
files that build a seeded generator for property and soak tests. Two of
them pass the generator to `testing/quick`, whose `Config.Rand` takes a
`math/rand` `*Rand`, so they cannot move to v2; the other six can, at the
cost of a different sequence for each seed. All are correct code that
matches. The applications report none.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits import specs. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: `Intn` and its siblings change names, `Seed` and `Read` have no
package-level replacement, and the generators produce different sequences.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
