# Shared Append Base Rule Admission, 2026-12-05

## Defect

`append` writes into the base slice's backing array when it has spare
capacity and allocates only when it does not. After

```go
left := append(prefix, "left")
right := append(prefix, "right")
```

`right` overwrites the element `left` holds whenever `prefix` has spare
capacity, so `left` silently changes when `right` is built, and only for
inputs that leave spare capacity. This is part of DEVELOP-6616 under
DEVELOP-6600.

## Sources

The Go specification on `append` ("If the capacity of s is not large enough
... Otherwise, append re-uses the underlying array") and gocritic's
`appendAssign` check, which reports a related shape, `x = append(y, ...)`
with a different base.

## Existing Coverage

`ignored-append-result`, `append-no-values` and `manual-append-loop` report
other append mistakes. `go vet` and Staticcheck do not report two appends to
one base.

## Contract

Within one top-level function, the rule reports the second of two
`append(base, ...)` calls that append at least one value when both results
are assigned to different plain variables, neither is `base`, `base` is a
variable named directly and not written between the two appends, the first
result is not reassigned before the second append, and the first result is
used after the second append and before its next plain assignment, which is
itself not a use. Such an assignment counts only when it is in the same
function or function literal as the second append and in a block enclosing
it, so `if !keep { left = nil }` does not hide the later use. Assignments, `var` declarations, range assignments,
address-of, including `grow(&base)` and the address of a field or element,
and calls of pointer-receiver methods, including on a field or element,
count as writes. A base whose last write before the first append is
`slices.Clip(...)`, a full slice expression, a slice literal, `make` with a
length and no capacity, `nil` or a `var` declaration without a value is
exempt, because its capacity equals its length and both appends allocate,
unless a for or range body enclosing the first append writes the base again
after it with anything but a clip, which can leave spare capacity for the
next iteration, as a loop that builds a path does.

## Near Misses

Each has a fixture: `base = append(base, ...)` growing one slice, a base
clipped with `slices.Clip` or declared from a full slice expression, a base
set from a slice literal, `make` without a capacity or `nil`, a first result
not used after the second append or overwritten before its next use, a base
reassigned, range-assigned, passed by address or given to a
pointer-receiver method between the appends, an append with no values, a
single append in a loop, appends on exclusive branches, and a base that is
a struct field. A base made with
spare capacity is reported, as are a first result reset only on one branch
and a path-building loop that clips the base once before the loop.

## False-Positive Boundary

The first append's innermost block must enclose the second append, so
appends on exclusive branches, and a first append nested deeper than the
second, are not reported. A base that is a parameter, a package variable or a call result is
reported, because its capacity, or the writes made elsewhere, cannot be
seen. The rule does not report a single append repeated by a loop.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, so the rule is preventive.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load in
that checkout because of in-progress cross-module changes.

## Preset

The rule joins the `suspicious` preset: two kept results that share a
backing array are rarely intended.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize the builtin and variable identity. It reads
whole files, skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether the results may share elements is a program decision.
