# Exposed Internal Collection Rule Admission, 2026-12-07

## Candidate

The [strict rules survey](strict-rules-survey-2026-12-03.md) listed
"returning internal slices and maps" under immutability, after Rust's shared
references, and did not shortlist it because the defensive copy is a design
choice and false positives dominate. The DEVELOP-6707 audit (row B2,
DEVELOP-6714) notes that the policy puts a correct but noisy rule in the
opt-in restriction preset rather than rejecting it. This record admits
`exposed-internal-collection` as that restriction rule.

## Existing Coverage

None. `leaked-guarded-state` reports guarded state that escapes its lock,
and `unexported-return` reports exported functions that return unexported
types; neither reports a method that hands out its receiver's own slice or
map.

## Contract

The rule reports a return statement of an exported method on an exported
type, outside test files, whose result is an unexported field selected
directly from
the receiver variable, such as `return r.names` or `return (r.index), true`,
when the field's type is a slice or map, including a named slice or map
type. An `Unwrap` method without parameters is left out: the errors
package defines `Unwrap() []error`, says callers must not change the
result, and `errors.Join` returns its own slice from it. The message names
the method, the kind of collection and the field.

Positives with fixtures: a slice field from a pointer receiver, a
parenthesized map field returned with a second result from a value
receiver, a named map type returned after a nil check, and a method with
parameters that returns an error slice, and a method of a generic type
returning its `[]T` field. Near misses
with fixtures: an appended copy, an unexported method, a field of a nested
struct, an exported field, which callers can already change, a
non-collection field, an indexed element, a slice expression, a
return inside a function literal, a method value, an anonymous receiver,
an exported method of an unexported type, a plain function, a field of
another value of the same type, an `Unwrap() []error` method, and a
method in a test file.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight modules of
applications A–D in the external application codebase that the run covers reports
no findings for the final rule. The first run reported four, all in
golib: three `Unwrap() []error` methods that return their error slice the
way `errors.Join` does, and one getter that returns an exported field,
which callers can already change. Neither is wrong code, so the rule now
leaves out parameterless `Unwrap` methods and exported fields, and the
full run repeated after each change confirmed the count. One golib
module did not load because of a type error in its own tests.

## Presets

Returning internal storage is sometimes a deliberate zero-copy view, and
the survey expected false positives to dominate if the rule claimed a
defect. Every finding is a real instance of the shape, so the rule goes to
the opt-in restriction preset for codebases that want getters to return
copies.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to tell fields from methods and to read
the field's type, and visits function declarations. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

None. A copy changes the method's cost and what callers observe, so the
change is left to the author.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
