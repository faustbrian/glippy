# Dereferenced New Rule Admission, 2026-12-07

## Convention

`*new(T)` allocates a zero `T` and reads it back at once; the zero value
can be written directly. gocritic reports this as `newDeref` and suggests
the replacement.

This ports one of gocritic's default checks for DEVELOP-6746.

## Existing Coverage

No Glippy rule reports this shape.

## Contract

The rule reports `*new(T)` where `new` is the builtin and its argument is a
type, for basic, pointer, slice, map, interface, array and struct types. A
type parameter is not reported, because no literal names its zero value,
and since Go 1.26 `new` of an expression is not reported either.

## Fixtures

The cases taken from gocritic's `newDeref` testdata, leaving out the
imported-package and duplicate interface cases, report with the same
replacement text: `false`, `""`, `0` and `0.0` for
the default literal types, `T(0)` or `T(0.0)` for other basic types,
`T(nil)` with a parenthesized pointer type, and `T{}`. Near misses cover a
type parameter, channel and function types, plain `new`, a dereference of a
variable, user functions and methods, and `new` of an expression.

## Divergence From gocritic

Unlike gocritic, complex types are reported as `T(0)` and `unsafe.Pointer`
as `unsafe.Pointer(nil)`; gocritic builds no valid suggestion for them.
gocritic suggests a replacement for every reported type, while this rule
offers an automatic fix only for struct and array types.

## Preset

The rule joins the opt-in `style` preset with the style category. The
`strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits only the node kinds it needs, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe `use-zero-value` fix is offered only for struct and array types,
whose zero value `T{}` is not a constant. A constant zero such as `0`, `""`
or `false` takes part in constant evaluation, so replacing `*new(T)` with
one can silently change a value (`*new(float64) + 0.1 + 0.2`), overflow
(`*new(uint) - 1`), or stop compiling (`n / int64(*new(int))`). A nil
conversion can likewise change how an expression is evaluated. Those types
are reported with the suggested replacement in the message and no fix.

`T{}` is not addressable, so the fix is also left out where the expression
must be: taken by address, assigned, incremented, ranged into, sliced, or
the receiver of a pointer-receiver method, directly or through fields and
array elements. It is left out inside the argument of `len` or `cap` too,
because `len` of an array value without calls is a constant, so `T{}` would
turn a non-constant expression into a constant one. In the header of an `if`, `for`, `range` or `switch` statement the
fix writes `(T{})`, because a bare composite literal there does not parse;
gofmt keeps the parentheses. The fix is withheld when the expression
contains a comment. A fixture applies every fix and loads the result to
check that it compiles.

## Frequency, Cost, And Dogfood

A read-only run on 2026-12-07 covered 264 module directories: the Go
modules of the external application codebase and every golib `go-*` module,
at any depth, as checked out locally. One golib module, `go-identity`'s
`apikey/postgres`, did not load from its local checkout.

The rule reported nothing, so it is preventive. A probe module confirms the rule reports through the command line, so the empty result is real. The check is one type lookup per dereference of a call.

## Compatibility

This is a new rule in an opt-in preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
