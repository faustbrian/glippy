# Package Level Cobra Command Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `package-level-cobra-command`, row B40 in part: the
[expert guidance survey](go-expert-guidance-2026-12-04.md) row on Cobra
and Viper, from go-skills' `cobra-viper/SKILL.md` ("The Command-First
Philosophy": factory-built commands). The survey found no production
imports of Cobra or Viper, because our CLIs use go-cli, and judged that
nothing needed enforcing.

## Existing Coverage

`safety/no-mutable-global` reports mutable package state where a project
configures it; it does not know Cobra commands.

## Contract

The rule reports each package-level variable whose type is
`github.com/spf13/cobra.Command` or a pointer to it, and underlines the
name. Fixtures use a replaced Cobra module: a single declaration, one in a
group, and a value declaration are reported; a blank variable, a function
value, and commands built inside a constructor are not.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports no findings; the command-line tools in the
run use go-cli, not Cobra.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits declarations. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None: moving commands into constructors changes how the command tree is
wired.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
