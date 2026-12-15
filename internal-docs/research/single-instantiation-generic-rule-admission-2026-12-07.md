# Single Instantiation Generic Rule Admission, 2026-12-07

## Candidate

The expert guidance survey records the Go team's guideline from
[When To Use Generics](https://go.dev/blog/when-generics#one-simple-guideline)
and the Google style guide: do not write a type parameter that only ever
takes one type. The survey left it unprototyped because it needs every
instantiation in the program. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
(row B23) admit it to restriction. This record admits
`single-instantiation-generic`.

## Existing Coverage

`unused-interface-or-generic` reports an internal generic declaration that
the load never instantiates. Nothing reported one that the load
instantiates with only one type-argument list.

## Contract

The rule reports an exported generic function or generic type, declared in
a non-test file of an internal package, when every instantiation of it in
the load uses the same type arguments. The message names that
instantiation, such as `Keep[*model.Order]`.

It reuses the module-wide view of `unused-interface-or-generic`, with the
same scope: only internal packages, whose importers all lie below the
internal directory's parent; nothing when the load lacks test variants,
as in an editor's `file=` query; nothing when any module package has a type
error; and nothing in a module whose own path has an internal element.

Instantiations inside the declaration itself and inside the methods of a
generic type do not count. An instantiation whose type arguments mention a
type parameter, such as a call from inside another generic function,
leaves the declaration unreported, because its real type arguments depend
on the enclosing function's instantiations.

Positives with fixtures: a function called twice with the same type, a
generic type instantiated in a composite literal, a two-parameter type
instantiated twice the same way, a recursive function whose only outside
instantiation is one type, a function only instantiated through another
generic function's instantiation, and a module type argument printed with
its package name. Near misses with fixtures: two type-argument lists, one
of them from a test file; a function instantiated only from inside a
generic function; open instantiations through pointers, slices, arrays,
channels, maps, generic types, function and struct types; a never
instantiated function; an unexported generic function; a generic function
outside an internal package; an interface; `file=` queries, ill-typed loads
and modules whose path has an internal element.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports no
findings. Both corpora have exported generic declarations in internal
packages, such as option and patch constructors and decoding helpers, and
each was instantiated with more than one type. One golib module did not
load because of a type error in its tests.

## Presets

A generic declaration with one instantiation is correct code, and some are
written ahead of a second use. The rule reports a design choice, so it
goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information and the dependency syntax of every module
package in the load. It skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Rewriting a generic declaration for one type is a design decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
