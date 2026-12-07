# Single Product Factory Rule Admission, 2026-12-07

## Candidate

The necessity ladder in spf13's go-skills playbook (`go/SKILL.md`, rung 7)
names the factory for one product, and the guideline "accept interfaces,
return structs" says the same from the caller's side. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
(row B41) admit it to restriction. This record admits
`single-product-factory`.

## Existing Coverage

None. `unexported-return` reports an exported function returning an
unexported type, which is the opposite direction.

## Contract

The rule reports a function, declared in a non-test file, whose result of
a non-empty interface type other than `error` receives, in every return
statement of its body that does not return `nil` there, a value of one and
the same concrete type. The message names both types, and a related span
marks the first return of the concrete type. Only the first such result of
a function is reported.

It does not report:

- methods, because a method often returns the interface to satisfy another
  interface;
- a function referenced in its package other than as the function of a
  call, such as one assigned to a variable of function type, because the
  function type may require the interface result;
- `error` results, where returning a concrete error type is the idiom and
  a nil pointer of that type would make a non-nil error; empty interfaces;
  type parameters;
- a function with a bare return or a return that forwards a call with
  several results, or one that returns a value whose type is already an
  interface;
- returns inside function literals.

Positives with fixtures: a constructor returning a struct value, one that
returns a pointer or `nil`, a first result beside an `error`, and one whose
function literal returns another type. Near misses with fixtures: two
concrete types, a forwarded interface value, an `error` result, an `any`
result, a bare return, a function used as a value, only `nil`, a type
parameter result, a function that only panics, a method, and a test file.

## Frequency And Classification

HITS

## Presets

A constructor that hides its implementation behind an interface is a
common, deliberate design, and changing its result type changes the API.
The rule goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information for one package. It skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. Changing a result type changes the function's API.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
