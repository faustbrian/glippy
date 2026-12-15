# Nested Else If Rule Admission, 2026-12-07

## Convention

An else block whose only statement is an `if` adds a nesting level that
`else if` writes directly. gocritic reports this as `elseif`.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports an `else` block that holds exactly one `if` statement
without an initializer or an `else` of its own. As with gocritic's default
`skipBalanced` setting, it skips the balanced shape where the `if` branch
also holds only an `if` statement.

## Fixtures

gocritic's `elseif` testdata gives the same two reports, including the
inner else of a chain, and no report for its balanced, `else if`,
two-statement, inner-else and initializer cases. An added near miss has an
else block holding a call.

## Divergence From gocritic

None.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits only the node kinds it needs, skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered: removing the braces must keep comments and statement
ownership, and gocritic offers none.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported one else block, in an application, which is the intended
shape. The check inspects each if statement once.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
