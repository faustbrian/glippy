# Nil Nil Return Rule Admission, 2026-12-07

## Candidate

Row B1 of the DEVELOP-6707 audit. The
[strict rules survey](strict-rules-survey-2026-12-03.md) listed golangci-lint's
`nilnil` check, `return nil, nil` from a function that returns a pointer and
an error, and left it out because its 269 syntactic hits were mostly
deliberate optional values. Legitimate uses make a rule opt-in, not
rejected, so DEVELOP-6714 admits `nil-nil-return` to the restriction preset.

## Existing Coverage

None. `nilness` reports dereferences of values proven nil, not the return
that hands one to a caller with a nil error, and `typed-nil-error-return`
reports a typed nil in the error result.

## Contract

The rule reports a `return` statement whose two operands are the untyped
`nil`, with or without parentheses, in a function declaration whose results
are exactly a nillable value and the predeclared `error`. The value's type
must be a pointer, interface (the empty interface included), map, channel,
function or `unsafe.Pointer`, nilnil's default checked types. Slices are
left out because a nil slice is a usable empty value, and type parameters
because their zero value need not be nil.

A function or method the package uses as a value rather than only calling
it, such as an analyzer's `Run` function stored in a struct, a method value
or a method expression, is not checked: the function type it is stored as
fixes its results, and that type's contract may allow `nil, nil`. Function
literals are not checked for the same reason. Uses in other packages are
not seen.

Positives with fixtures: each checked type, `any` and `interface{}`, named
results, a parenthesized `nil`, and a generic function called with two type
arguments. Near misses with fixtures: a function literal, a slice result,
a non-nil value, a non-nil error, a bare return, three results, a
non-nillable value, two pointer results, an error type other than `error`,
type parameters, a converted `(*T)(nil)`, a nested literal with another
signature, a forwarded call, a function stored in a struct field, a method
value, a method expression, and an instantiated generic function value.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
199 findings: 109 in applications A–D (80 production) and 90 in golib (64
production). An earlier run that also checked function literals and
functions used as values reported 466, mostly analyzer `Run` functions and
test fakes whose function type fixes their results. The production
findings are deliberate optional values: decoders returning nil for an
absent or null JSON value (`any`, `json.RawMessage` maps, `*string`,
`*time.Time`), `driver.Valuer` methods returning a SQL NULL, and lookups
with nothing to find. They match the contract and none is a defect. One
golib module did not load because of a type error in its tests.

## Presets

Returning nil with a nil error is a deliberate optional-value idiom in many
code bases, so the rule is opt-in in the restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations and literals. It
skips generated files, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. The replacement, a sentinel error or a found result, changes the
function's contract.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
