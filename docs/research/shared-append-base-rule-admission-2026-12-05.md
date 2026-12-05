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
used after the second append. A base whose last write before the first append
is `slices.Clip(...)` or a full slice expression is exempt, because its
capacity equals its length and both appends allocate.

## Near Misses

Each has a fixture: `base = append(base, ...)` growing one slice, a base
clipped with `slices.Clip`, a first result not used after the second append, a
base reassigned between the appends, an append with no values, and a base
that is a struct field.

## False-Positive Boundary

Source order stands in for control flow, so appends on exclusive branches
whose first result is used after both are still reported. A base known to
have no spare capacity through other means is reported unless the clip is
visible. The rule does not report a single append repeated by a loop.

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
