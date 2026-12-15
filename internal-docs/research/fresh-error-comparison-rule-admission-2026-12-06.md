# Fresh Error Comparison Rule Admission, 2026-12-06

## Defect

`fmt.Errorf` and `errors.New` allocate a new error value on every call,
and `errors.Join` does whenever one of its errors is not nil. Comparing
such a value with `==` or `!=` can never match another error:

```go
if err == fmt.Errorf("lookup: %w", ErrNotFound) {
	return nil
}
```

is always false, even when `err` wraps `ErrNotFound`, and
`fmt.Errorf(...) != nil` is always true. The check was meant to be
`errors.Is` against the sentinel, or it is dead code. The candidate came
from the DEVELOP-6620 review and is part of DEVELOP-6710 under
DEVELOP-6707.

## Sources

The `errors` and `fmt` package documentation: `errors.New` "returns an
error that formats as the given text. Each call to New returns a distinct
error value even if the text is identical"; `fmt.Errorf` returns either
such a value or a new value wrapping its `%w` operands; `errors.Join`
returns nil only when every argument is nil. The Go specification compares
interface values holding pointers by pointer identity.

## Existing Coverage

`sentinel-error-comparison`, in `restriction`, reports `==` against a
package-level sentinel. Nothing reports a comparison against a newly
created error.

## Contract

The rule reports `==` and `!=`, in either operand order, and a switch
case or tag, whose operand is a call to `fmt.Errorf` or `errors.New`, a
call to `errors.Join` with such a call among its arguments, or a local
variable declared from one of these by `:=` or `var` and used nowhere but
in such comparisons, also inside a function literal that captures it. It
checks function declarations and package-level function literals, with the
function literals inside them. A comparison of the variable with itself
is not reported.

## Near Misses

Each has a fixture: a sentinel comparison, `errors.Is`, `errors.Join` of
errors that may all be nil, a fresh variable reassigned, addressed,
reassigned by a range loop, passed to a function whose result it is
compared with, or compared with itself, a tagless switch, a value from
another function, a field assigned a fresh error, an `errors` name that is
not the standard package, a captured fresh local that a closure assigns or
addresses, and a switch on a fresh local with itself as the case.

Positives: a direct `fmt.Errorf` with `%w`, `errors.New` on the left of
`!=`, `errors.Join` with a fresh argument, fresh locals declared by `:=`,
`var` and a two-value `:=`, `fmt.Errorf(...) != nil`, a fresh call as a
switch case and as a switch tag, a fresh local compared only inside a
function literal, a package-level function literal, two fresh calls
compared with each other, reported once, and fresh locals used as a
switch tag and case.

## False-Positive Boundary

A fresh local that is passed on, stored, returned, assigned or addressed
anywhere, including in a closure, is not followed, because the same value can come back and compare equal, as in
tests that inject an error and check that it is returned unchanged. The
first form of the rule followed every local declared from a fresh call
and reported 83 such test comparisons, all correct; the contract above
drops them.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the external application codebase and golib
at any depth, 268 modules including Glippy, finds no reports, so the rule
is preventive.

## Preset

Every report is a comparison whose result is fixed, which is a definite
bug: either the error check never matches or the condition is dead. The
rule joins the default `correctness` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the `errors` and `fmt` functions and
local variables. It skips generated files and packages with type errors,
reports in test files too, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Whether `errors.Is` against a sentinel or removing the check is
right depends on the intent.
