# Exhaustive Switch Modes Admission, 2026-12-06

## Defect

`missing-enum-switch-case` ports nishanths/exhaustive v0.13.0, but the
feasibility record left out three of its modes because no consumer used
them: `explicit-exhaustive-switch`, `default-case-required` and
`package-scope-only`. Having no consumer is not a reason to leave a check out,
so they are added as options. Part of DEVELOP-6711.

## Existing Coverage

The rule already honored `//exhaustive:ignore`,
`//exhaustive:enforce-default-case-required`, `default-signifies-exhaustive`
and the two ignore patterns. It parsed `//exhaustive:enforce` and
`//exhaustive:ignore-default-case-required` only to reject conflicting
directives.

## Contract

Three boolean options, each off by default, so existing configurations
report exactly what they did:

- `explicit-exhaustive-switch`: only switches with an `//exhaustive:enforce`
  comment are checked. Every other switch is skipped, as upstream's flag of
  the same name does.
- `default-case-required`: every checked switch must also have a `default`
  clause, reported as `missing default case in switch of type T`, unless the
  switch carries `//exhaustive:ignore-default-case-required`. The
  `//exhaustive:enforce-default-case-required` directive keeps working
  without the option. A switch with neither every member nor a default is
  reported once, for the missing default, as before.
- `package-scope-only`: only types declared at package scope are enums. A
  switch on a type declared inside a function is skipped. A type parameter's
  constraint can only name package-scope or imported types, so a switch on a
  type parameter is unaffected.

The modes apply to `missing-enum-switch-case` only. `missing-enum-map-key`
gains no `explicit-exhaustive-map` or `package-scope-only` option in this
change; both are documented as limitations. A directive above a labeled
switch attaches to the label and is not seen, as upstream.

## Near Misses

One fixture runs under each option and with none:

- default: a function-local enum switch and two incomplete package-enum
  switches are reported, and complete switches with or without a default are
  not;
- `explicit-exhaustive-switch`: only the switch marked `//exhaustive:enforce`
  is reported, and the unmarked incomplete switches are not;
- `default-case-required`: the three switches without a default and the
  complete switch without a default are reported, the switch marked
  `//exhaustive:ignore-default-case-required` and the switch with a default
  are not;
- `package-scope-only`: the function-local enum switch is not reported, and
  the package-enum switches are.

Combination rows run the same fixture under explicit mode with a required
default, under explicit mode against a switch marked only
`//exhaustive:enforce-default-case-required`, under a required default with
`default-signifies-exhaustive`, and under package scope with a required
default. The metadata test pins the option list.

## False-Positive Boundary

`default-case-required` reports complete switches by design; it is the
upstream policy for code that must handle values outside the declared
members, such as data read from storage. `explicit-exhaustive-switch` can only
remove reports. `package-scope-only` can only remove reports.

## Frequency And Classification

A read-only run over the external application codebase's applications and
the reusable `go-*` modules (256 modules; 7 did not load because their local
dependencies are out of step) used `glippy lint --config=<file>
--only=missing-enum-switch-case --reporter=short ./...` in each module, once
with the rule alone and once with each option:

| Configuration | Reports | Applications | `go-*` modules |
| --- | --- | --- | --- |
| rule only | 1,199 | 409 | 790 |
| `explicit-exhaustive-switch` | 0 | 0 | 0 |
| `default-case-required` | 1,380 | 422 | 958 |
| `package-scope-only` | 1,199 | 409 | 790 |

- `explicit-exhaustive-switch` reports nothing because no module marks a
  switch with `//exhaustive:enforce`; a project that adopts the mode opts
  switches in one at a time.
- `default-case-required` adds 181 reports. Of its 1,380, 496 are missing
  default clauses: the 315 incomplete switches without a default, now
  reported for the default first, and 181 complete switches without one. The
  other 884 are incomplete switches that have a default.
- `package-scope-only` reports exactly the same locations as the rule alone,
  so no module switches over an enum declared inside a function.

The baseline numbers are the existing rule's, which is already opt-in; the
modes change only what a project that enabled it sees.

## Preset

The rule stays in `restriction`. Each option only changes what a project
that already enabled the rule sees.

## Tier, Generated Files, Versions, And Suppressions

Unchanged: types tier, generated files and packages with type errors are
excluded, Go 1.25 and later, ordinary suppressions and the `//exhaustive:`
directives.

## Fix

None, as for the rule.

## Compatibility

Three new options that default to the previous behavior. This is a minor
change.
