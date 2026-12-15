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
comment. No fix is offered inside the argument of `len` or `cap`, where
`len((&T{}).arr)` is a constant and `len(new(T).arr)` is not, so either
rewrite changes constness, nor for `prefer-new` where the name `new` does
not resolve to the predeclared function, as in a function with a
parameter named `new`. In both cases the diagnostic carries a withheld-fix
record with the new `semantics` reason, which the fix-safety spec and the
machine output now list beside `comments`; this is an additive value in
schema version 1. Fixtures pin both records.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, first reported 929 findings, 143 of
them false positives: since Go 1.26, `new` also takes a value, as in
`new(mustAmount(t, "1"))`, and the rule took the value's struct type for
a type argument. The rule now requires a type argument. The full rerun
reports 786 findings with the default form, 216 in applications A–D and
570 in golib, 307 in test files. 580 are `new(big.Int)` and
`new(big.Rat)`, which the `math/big` documentation itself uses; the rest
are `bytes.Buffer`, `atomic.Int32`, listener configurations and test
doubles. All are correct by the contract and none is a defect. One golib
module did not load because of a type error in its own tests.

## Presets

Restriction, because both spellings are correct and the style guides
disagree.

## Tier, Generated Files, Versions, And Suppressions

Types tier on calls and unary expressions. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honours
ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
