# Copy Into Empty Slice Rule Admission, 2026-12-05

## Defect

`copy` copies `min(len(dst), len(src))` elements and ignores capacity, so

```go
dst := make([]byte, 0, len(src))
copy(dst, src)
```

copies nothing and `dst` stays empty. The caller silently gets no data. The
candidate came from a comment on DEVELOP-6616.

## Sources

The Go specification on `copy` ("The number of elements copied is the
minimum of len(src) and len(dst)").

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports a copy into a
zero-length slice.

## Contract

Within one top-level function, the rule reports `copy(dst, src)` when `dst`
is a plain variable of slice type whose last write before the copy set it to
`make` with a constant zero length, an empty slice literal, `nil` or a `var`
declaration without a value. Any other assignment, increment or address-of of
the variable in between counts as a possible resize.

## Near Misses

Each has a fixture: a slice made with the source's length, an append before
the copy, a reslice to the needed length, the variable's address passed to a
function, and a `make` with a non-constant length.

## False-Positive Boundary

Source order stands in for control flow, so a copy inside a loop whose
destination grows later in the loop body is reported. That shape is unusual,
because the grown slice would also need a reslice to receive the copy.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, so the rule is preventive.

## Preset

The rule joins the `suspicious` preset: a copy that can never copy anything
is a mistake.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for constant lengths and slice types. It reads whole
files, skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. Sizing the slice and appending are both correct repairs, and the right
one depends on the code around it.
