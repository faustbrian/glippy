# Double Comparison Rule Admission, 2026-12-07

## Candidate

DEVELOP-6713 reopens clippy's `double_comparisons`, which the
[clippy catch-up review](clippy-catch-up-2026-12-03.md) never decided:
Glippy "does not mirror the lint". This record admits it as
`double-comparison`.

## Existing Coverage

`identical-operands` reports one comparison of an operand with itself, and
`subsumed-condition` reports else-if conditions an earlier branch covers.
Neither merges two comparisons of the same operands into one.

## Contract

The rule reports a `||` or `&&` whose two direct operands, after
parentheses, compare the same two operands, in either order:

- `a == b || a < b` is `a <= b`, and `a == b || a > b` is `a >= b`;
- `a < b || a > b` is `a != b`;
- `a <= b && a >= b` is `a == b`.

Each operand must be repeatable: it contains no call other than a
conversion or a pure builtin, and no receive. `a < b || a > b` is not
reported when the operands may hold a float, because it is false for NaN
where `a != b` is true. The other three forms give the same result for NaN:
both sides of the pair are false, and so is the merged comparison.

Positives with fixtures: each form in both orders, operands written in the
other order on one side, strings, floats for the three NaN-safe forms,
index-expression operands, and a comment inside the pair (reported, fix
withheld). Near misses with fixtures: `f < g || f > g` on floats,
`a == b || a <= b`, `a <= b || a >= b`, `a == b && a < b`, different right
operands, call operands, `a != b || a < b`, a non-comparison on either
side, and `a == b || b == a`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports 2
findings, both in one application's production code: `recordCount < 0 ||
recordCount == 0`, which is `recordCount <= 0`. Both are correct by the
contract, and the fix gives the shorter comparison. One golib module did
not load because of a type error in its tests.

## Presets

The findings are real simplifications with a safe fix, the rule never
reports a pair that one operator does not express, and the shape has no
legitimate reason to be kept, so the rule belongs to the opt-in style
preset with the other simplifications, such as `redundant-bool-comparison`,
rather than to restriction.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and visits binary expressions. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

`merge-comparisons` replaces the pair with the single comparison, using
the source of the ordering comparison's operands, or of the first
comparison's for `!=` and `==`. It is safe: the operands are repeatable, so
evaluating each once instead of twice gives the same value, and the merged
comparison binds more tightly than the `||` or `&&` it replaces. It is
withheld when the pair contains a comment.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.
