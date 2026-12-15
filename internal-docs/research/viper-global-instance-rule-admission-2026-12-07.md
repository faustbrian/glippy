# Viper Global Instance Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `viper-global-instance`, row B40 in part: the [expert
guidance survey](go-expert-guidance-2026-12-04.md) row on Cobra and Viper,
from go-skills' `cobra-viper/SKILL.md` ("no Viper singleton"). The survey
found no production imports of Viper.

## Existing Coverage

`api/forbidden-call` can forbid each Viper function by name where a
project configures it, outside tests.

## Contract

Viper's top-level functions that have a `*viper.Viper` method of the same
name delegate to the global instance, `viper.GetViper` returns it, and
`viper.Reset` replaces it. The rule reports references to those functions,
called or not, and underlines the qualified name. `viper.New`,
`viper.NewWithOptions` and option constructors have no method twin and are
allowed. Fixtures use a replaced Viper module: `Set`, `GetString` as a
call and as a value, `GetViper` and `Reset` are reported;
`NewWithOptions`, `KeyDelimiter` and calls on an instance are not, and a
Viper package without a `Viper` type reports nothing.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports no findings; no module in the run uses
Viper.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits selector expressions. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

None: the instance has to reach the code that reads the configuration.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
