# Reflect DeepEqual In Test Rule Admission, 2026-12-07

## Candidate

DEVELOP-6715 row B16 of the
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
admits "go-cmp over `reflect.DeepEqual`" from the
[expert guidance survey](go-expert-guidance-2026-12-04.md). The survey found
wide use in tests and no `cmp.Diff`, and left it unenforced because the
sources disagree and switching adds a dependency. A conflict between
defensible styles is the restriction case, so this record admits
`reflect-deep-equal-in-test` as a restriction rule.

## Existing Coverage

The policy rule `api/forbidden-call` can forbid exact functions, but it never
analyzes test files, because go-analysis loads packages without tests.
`deep-equal-errors` reports `reflect.DeepEqual` on error values only, a
correctness defect in any file.

## Contract

The rule reports a direct call of `reflect.DeepEqual`, resolved through type
information so a renamed import counts, in a file whose base name ends in
`_test.go`. The message names the call; the help suggests `cmp.Diff`, or
`slices.Equal` and `maps.Equal` for slices and maps of comparable values,
which need no dependency since Go 1.21.

Positives with fixtures: a call through the plain import and through a
renamed one. Near misses with fixtures: the same call in a non-test file,
`reflect.DeepEqual` used as a function value, another `reflect` function,
and a method named `DeepEqual` on a local type.

## Frequency And Classification

The same capped, read-only run, with test files loaded, reports 1,706
calls: 950 in applications A–D and 756 in golib, all in test files as the
contract requires. A sample read across modules found ordinary comparisons
of decoded structs, slices and maps against expected values; each is a
`reflect.DeepEqual` call in a test, so none is a false positive, and none
is a defect, because `reflect.DeepEqual` answers correctly. One golib
module did not load because of a type error in its tests.

## Presets

`reflect.DeepEqual` gives a correct answer; the rule enforces a testing style
the sources disagree on, so it goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the call. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None: `cmp.Diff` is a new dependency and its options depend on the compared
types.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this is
a minor change.
