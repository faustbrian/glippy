# Switch True Rule Admission, 2026-12-07

## Convention

A tagless switch compares its cases against `true`, so `switch true { ... }`
spells out the default. gocritic reports this as `switchTrue`.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports a `switch` whose tag is an identifier that resolves to the
predeclared `true` constant, with or without an initializer.

## Fixtures

Three of gocritic's four `switchTrue` positives report and the fourth, below,
is a deliberate near miss; its negatives do not report. Added near misses: `switch (true)` and `switch x > 0`.

## Divergence From gocritic

gocritic matches the name `true` syntactically, so it also reports `switch
true := false; true {}`. Removing that tag changes the switch, so this rule
reports only the predeclared constant.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits only the node kinds it needs, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe `remove-true-tag` fix deletes the tag and the blanks before it,
leaving `switch {` or `switch init; {`, which gofmt accepts. Comments before
the tag stay in place.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported nothing, so it is preventive. A probe module confirms the rule reports through the command line, so the empty result is real. The check is one identifier lookup per switch.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
