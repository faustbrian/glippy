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
declaration without a value, when that write is in the same function or
function literal as the copy and in a block that encloses the copy. Any
other assignment, range assignment, increment, address-of, including of a
field or element, or pointer-receiver method call on the variable in between
counts as a possible resize.

## Near Misses

Each has a fixture: a slice made with the source's length, an append before
the copy, a reslice to the needed length, the variable's address passed to a
function, a `make` with a non-constant length, an `if`/`else` that sizes the
slice in one arm and empties it in the other, a copy in a closure that runs
after a later sizing write, a loop that empties the slice after the copy,
a sliding window that resizes the slice later in the loop body, a range
loop that assigns the slice, and a pointer-receiver method that resizes it.
An empty `var` in the same block as the copy is reported.

## False-Positive Boundary

A copy inside a loop that does not hold the empty write is not reported
when the loop writes the destination anywhere in its body, post statement or
range assignment, because a later iteration copies into the resized slice.
Other control flow is judged by the empty write's block, which must enclose
the copy in the same function.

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
