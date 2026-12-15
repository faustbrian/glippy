# Verbose Assignment Rule Admission, 2026-12-07

## Convention

An assignment such as `x = x * 2` repeats its operand on the right side,
where `x *= 2` names it once, and `x = x + 1` and `x = x - 1` are `x++` and
`x--`. The repetition invites an edit to one copy and not the other.
gocritic reports this as `assignOp`.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports a single `=` assignment whose right side is a binary
expression with one of `+ - * / % & | ^ << >> &^`, whose left operand has the
same source text as the assigned operand, and whose assigned operand has no
side effects: identifiers, literals, selectors, index, star, unary (except
receive), binary and parenthesized expressions, composite literals, and
calls that are conversions, following go-ruleguard's `Pure` filter. A right
operand that is the literal `1` with `+` or `-` is reported as `x++` or
`x--`.

## Fixtures

All 13 positives from gocritic's `assignOp` testdata report with the same
replacement text, and its negatives, written with assignment operators, do
not. Added positives cover a map element, string concatenation, a binary
index expression, a parenthesized operand and a composite-literal map key.
Added near misses: `x = (x + y)`, `x = y + x`, `x = x - y + 1`, a call that
is not a conversion, a channel receive in the operand or in a composite
key, a type assertion, `b = b && c`, a tuple assignment and `:=`.

## Divergence From gocritic

gocritic compares the two operands as syntax trees, so operands that
differ only in spacing are reported there and not here.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits only the node kinds it needs, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe `use-assignment-operator` fix rewrites the statement to the
operator form. `x op= y` evaluates `x` once, which is the same as `x = x op
y` when `x` has no side effects, and the right operand keeps its source
text, so precedence cannot change: the matched shape already has `op` as the
outermost operator with `x` as its whole left operand. The fix is withheld
when the statement contains a comment.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported 60 assignments in 23 modules, 7 in the applications and
53 in golib, one of them in a test file. Every report is the intended
shape, such as `size = size + 32` or `offset = offset + len(literal)`, and
none is a defect. Each assignment costs a comparison of two source slices.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
