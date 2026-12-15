# Redundant Dereference Rule Admission, 2026-12-07

## Convention

A selector on a struct pointer and an index on a pointer to an array
dereference the pointer themselves, so `(*p).f` is `p.f` and `(*p)[i]` is
`p[i]`. gocritic reports this as `underef`.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports a selector or index whose operand is a parenthesized
dereference of a pointer whose element is neither a pointer nor an
interface. Indexing is reported only for a pointer to an array type, written
without a defined pointer or array type, as in gocritic. As with gocritic's
default `skipRecvDeref`, calls of pointer-receiver methods are skipped, and
so is any method selected through a defined pointer type, where the
shorthand covers only fields.

## Fixtures

The cases taken from gocritic's `underef` testdata report with the same
simplified text,
including the double dereferences that lose one level, and its negatives do
not. Added cases: a value-receiver method value, a receive operand, which
keeps its parentheses, a named pointer-to-array type and a type parameter
constrained to a pointer, which are near misses.

## Divergence From gocritic

gocritic's suggestion for `(*<-ch).f` drops the parentheses and would not
compile; this rule keeps them.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits only the node kinds it needs, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe `remove-dereference` fix removes `(*` and `)`, or one `*` of a
double dereference. The result denotes the same variable or value and
panics the same way on a nil pointer. An operand that is not a primary
expression, such as `<-ch`, keeps its parentheses. The fix is withheld when
the dereference contains a comment.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported nothing, so it is preventive. A probe module confirms the rule reports through the command line, so the empty result is real. The check is one type lookup per parenthesized dereference.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
