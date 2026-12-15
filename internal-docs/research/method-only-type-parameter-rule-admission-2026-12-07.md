# Method-Only Type Parameter Rule Admission, 2026-12-07

## Candidate

The [expert guidance survey](go-expert-guidance-2026-12-04.md) records
"Take the interface instead of a type parameter used only to call its
methods" from the Go blog post
[When To Use Generics](https://go.dev/blog/when-generics#dont-replace-interface-types-with-type-parameters),
with 1 production and 6 test candidates, and did not shortlist it for high
false positives. The DEVELOP-6707 audit (row B22, DEVELOP-6714) puts it
in the restriction preset instead. The DEVELOP-6707 audit row describes the direction
loosely as "interface where a methods-only type parameter fits"; the
survey row and its source say the opposite, a type parameter where an
interface fits, and this rule follows the source.

## Existing Coverage

None. `unused-interface-or-generic` reports generics nothing instantiates.

## Contract

The rule reports a type parameter of a function, not a method, when:

- its constraint is an interface described by its methods alone, with at
  least one method, so `any`, `comparable`, unions and approximation
  constraints are left out;
- it appears only as the whole type of parameters, never in a result, in a
  composite type such as `[]T` or `...T`, in the body, or in another type
  parameter's constraint;
- the body uses those parameters only as receivers of method calls, at
  least once.

The survey's sampled false positives were a union constraint and generic
wrappers that return the type parameter to avoid a typed-nil interface;
the first two conditions leave both out. The message names the constraint
as written in the source.

Positives with fixtures: an imported interface, a local named interface
with two parameters, two type parameters in one function, and an inline
interface literal. Near misses with fixtures: passing the value on,
returning it, a slice of it, a variadic parameter, a local variable of the
type, a union, `any`, `comparable`, a constraint with a type term and a
method, a method value, an unused parameter, a type parameter used only in
the body, a generic type's method, an assignment to the parameter, and
self-referential constraints such as `interface{ Less(T) bool }`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight modules of
applications A–D in the external application codebase that the run covers reports
one finding, in an application: a helper
`stringifyIdentifier[T fmt.Stringer](identifier T, err error)` that calls
`identifier.String()` when `err` is nil. An `fmt.Stringer` parameter does
the same job, so the finding is correct by the contract, and the code is
not wrong. One golib module did not load because of a type error in its
own tests.

## Presets

The Go team's guidance is clear, but a type parameter can still avoid the
allocation that boxing into an interface costs, so the rule goes to the
opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to read constraints and resolve uses, and
visits function declarations. It skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Callers that instantiate the function explicitly change too.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
