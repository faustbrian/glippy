# Glippy Unreleased Changes

Status: draft notes for the next release

## Sentinel Checks Through Named Results

`nil-flow` now reads a result declared or inferred non-nil beside a
sentinel error past `errors.Is(err, Sentinel)` or `err == Sentinel` also
when the error is a named result of a function with a deferred call,
which Go keeps in memory, so such callers are no longer reported.

## Unobserved Zero Values In Constructor-Only

`domain/constructor-only` no longer reports a zero `var` declaration of a
governed type whose first mention after the declaration assigns it without
reading it, as in `var a money.Amount` followed by `a, err := money.Parse(s)`.
That first mention may also be an `if` with an `else`, or a `switch` or type
switch with a `default`, when every branch assigns the variable first and no
`goto` or `break` can skip the assignment. A variable assigned only inside a
loop, an `if` without an `else` or a `switch` without a `default` is still
reported, because its zero value can escape. A zero value returned beside the
constant `false` in any position, as in `return money.Amount{}, false, nil`,
now counts as a failure path like a trailing `false`, unless another result is
the constant `true`.
