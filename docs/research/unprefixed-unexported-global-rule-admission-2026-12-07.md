# Unprefixed Unexported Global Rule Admission, 2026-12-07

## Candidate

Row B14 of the DEVELOP-6707 audit, third part: the Uber style guide's
"Prefix Unexported Globals with _". The [expert guidance
survey](go-expert-guidance-2026-12-04.md) left it out because the Google
style guide asks for no underscores in names. A conflict between styles is
the restriction case, so DEVELOP-6714 admits it.

## Existing Coverage

`identifier-naming` reports underscores inside names but accepts a
leading underscore, so the two rules can be enabled together. Nothing
requires the prefix.

## Contract

The rule reports every unexported package-level variable or constant
whose name does not start with `_`, as the Uber guide asks. Following the
guide's exception, a name spelled `err` or `err` followed by an
upper-case letter is exempt when its type implements `error`. Exported
names, the blank identifier, functions and types are not reported. Test
files are checked, because their package-level names share the package
scope.

Positives with fixtures: a constant, a variable in a group, a name that
starts with `err` but continues in lower case, an `err`-prefixed name
whose type is not an error, and a constant declared beside a blank name.
Near misses with fixtures: `_`-prefixed names, an exported name, the blank
identifier, an error value named `errMissing`, and a local variable.

## Fix

None. A rename touches every use in the package.

## Frequency And Classification

FREQ

## Presets

Restriction, because the style guides disagree.

## Tier, Generated Files, Versions, And Suppressions

Types tier on files, to recognize error values. It skips generated files
and packages with type errors, supports Go 1.25 and later, and honours
ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
