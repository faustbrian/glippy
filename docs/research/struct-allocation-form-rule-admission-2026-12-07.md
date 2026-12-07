# Struct Allocation Form Rule Admission, 2026-12-07

## Candidate

Row B14 of the DEVELOP-6707 audit, first part: `new(T)` against `&T{}`.
The [expert guidance survey](go-expert-guidance-2026-12-04.md) left it out
because the sources disagree: the Uber style guide asks for `&T{}` so that
zero and non-zero struct allocations look alike, and the Google style
guide accepts both. A conflict between defensible styles is the
restriction case, with the choice configurable, so DEVELOP-6714 admits it.

## Existing Coverage

`dereferenced-new` reports `*new(T)`, a different shape. Nothing reports
the choice between `new(T)` and `&T{}`.

## Contract

By default the rule reports `new(T)` when `T` is a struct type, through a
name, an alias or a struct literal type, and suggests `&T{}`. With
`prefer-new = true` it reports `&T{}` with no elements for a struct type
and suggests `new(T)`. Type parameters, non-struct types and composite
literals with elements are never reported.

Positives with fixtures: a named struct, an alias, a struct literal type,
a call in an `if` header and a call containing a comment, and, with
`prefer-new`, an empty composite literal. Near misses with fixtures: a
named integer type, `new(int)`, a literal with elements, an array literal
and a type parameter.

## Fix

`rewrite-struct-allocation` is safe: both spellings allocate a zero `T`
and return its address, and neither evaluates anything else. The fix to
`&T{}` is parenthesized in the header of an `if`, `for` or `switch`,
where the parser needs it, and is withheld when the expression contains a
comment.

## Frequency And Classification

FREQ

## Presets

Restriction, because both spellings are correct and the style guides
disagree.

## Tier, Generated Files, Versions, And Suppressions

Types tier on calls and unary expressions. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honours
ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
