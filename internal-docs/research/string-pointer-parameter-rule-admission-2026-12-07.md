# String Pointer Parameter Rule Admission, 2026-12-07

## Candidate

The [expert guidance survey](go-expert-guidance-2026-12-04.md) records "No
`*string` parameters" from Code Review Comments ("Pass Values") and the
Google style guide, with 353 production and 21 test hits, and did not
shortlist it because our code uses `*string` for optional values. The
DEVELOP-6707 audit (row B19, DEVELOP-6714) notes that legitimate uses make
a candidate a restriction rule, not a rejected one. This record admits
`string-pointer-parameter` to the restriction preset.

## Existing Coverage

None. `pointer-to-reference-type` reports pointers to interfaces, maps,
channels and functions, not to strings.

## Contract

The rule reports each parameter of a function or method declaration whose
type is exactly `*string` when the body never assigns through it, as
`*name = value` or `*name += value` would for an out-parameter. A blank
parameter is not reported, nor is a method whose receiver type implements
an interface, from its package or a package it imports, that declares a
method of the same name, because the interface fixes the signature. The
finding underlines the parameter's name.

Positives with fixtures: a nil-checked optional parameter, two parameters
in one group, and a method parameter. Near misses with fixtures: a method
an interface in the same package declares, assignment and compound
assignment through the pointer, a pointer to a named string type, a value
parameter, a blank parameter, a double pointer, a pointer to a slice, a
map of string pointers written through an index, and a function literal.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight modules of
applications A–D in the external application codebase that the run covers
reports 456 findings, 446 in the applications and 10 in golib; 97 are in
test files. 203 parameters are named `value`, mostly optional-value
helpers such as `func optionalValue(value *string) (string, bool)`, and
most of the rest are optional query filters passed on to SQL. Every
sampled finding is a `*string` used as an optional value: correct by the
contract and correct code, as the survey found. One golib module did not
load because of a type error in its own tests. The run predates the exemption
for methods whose signature an interface fixes, which can only lower the
count.

## Presets

Every finding is a real `*string` parameter, but a pointer is a common and
defensible way to say a value is optional, so the rule goes to the opt-in
restriction preset for codebases that model optional values another way.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to recognize the predeclared string type
through aliases, and visits function declarations. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

None. Every caller changes with the signature.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
