# Ineffective Sort Conversion Rule Admission, 2026-12-05

## Defect

`sort.Float64Slice`, `sort.IntSlice` and `sort.StringSlice` are types, not
functions. `x = sort.StringSlice(x)` converts `x` and assigns it back
unchanged, so nothing is sorted.

Staticcheck reports this as SA4029. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports it. `sort-wrapper-call` reports the effective
`sort.Sort(sort.IntSlice(x))`, which sorts.

## Contract

The rule reports a plain `=` assignment of one variable to the conversion of
the same variable to one of the three sort types, when the variable's type,
through aliases, is an unnamed slice. It looks through parentheses around the
target, the conversion, the converted type and the argument, and through type
aliases of the sort types. A package imported under another name or with a
dot import is recognized.

## Near Misses

These do not report, and each has a fixture: a variable that already has the
sort type; a conversion of a different variable; a multiple assignment; a
short variable declaration; an index expression target; a conversion wrapped
in another conversion; conversions to a local slice type or to `[]string`; a
call that is not a conversion; a plain copy; and a conversion to
`sort.Interface`.

## Parity With Staticcheck

On Staticcheck's two SA4029 fixtures the rule reports exactly Staticcheck's
three assignments, with Staticcheck's message. Like Staticcheck, it also
reports parenthesized forms and conversions through an alias of a sort type. It
also follows aliases declared inside a function, where Staticcheck follows
only package-level ones, so `type S = sort.StringSlice` inside a function
followed by `a = S(a)` is reported only by Glippy. An alias from another
package, such as `other.SS(a)`, is reported without a fix, because the
qualifier is not the sort package.

## Preset

The rule joins the `suspicious` preset with the categories named below. Adding
a rule to the default preset is an adoption-affecting change under the
compatibility policy, so like the other Staticcheck ports it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted in a separate, announced change.

Categories: correctness and suspicious.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information. It visits assignments, skips generated files
and packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The suggestion fix `call-sort-function` replaces the assignment with
`sort.Strings(x)`, `sort.Ints(x)` or `sort.Float64s(x)`, as Staticcheck does.
It is a suggestion because the code then sorts, which it did not do before.
It is offered only when the conversion names the type through the sort
package's name, so not after a dot import or through an alias, and not when a
comment inside the assignment would be lost. Staticcheck always writes
`sort.X`, which does not compile under a renamed or dot import.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each assignment costs a constant-time check.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
