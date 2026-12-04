# Redundant Full Slice Rule Admission, 2026-12-04

## Defect

A full slice expression on a value that is already a slice does nothing:

```go
process(values[:])
```

Slicing an array with `a[:]` produces a slice, which is why the form is
common. On a slice, `s[:]` returns the same slice, with the same type,
pointer, length and capacity, and on a string it returns the same string, so
the brackets only suggest a copy or conversion that does not happen. This is the Go form of clippy's
`unnecessary_as_slice`, recorded as planned in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler accepts the expression. `go vet` does not report it, and
gofmt's `-s` simplification only shortens `s[a:len(s)]` to `s[a:]`.
Staticcheck has no check for a full slice of a slice. gocritic's `unslice`
check, which is enabled by default, reports the same shape, and gocritic runs
in the checkout, document, forex and rate applications. The other
applications, the reusable modules and Glippy users have no such check, and
no Glippy rule covers it.

## Contract

The rule reports a slice expression, at its source range, when:

- it has no low, high or max index, so it is exactly `x[:]`; and
- the operand's type, after aliases and defined types are resolved to their
  underlying type, is a slice or a string, the operand is not a constant, and
  its type is not a type parameter.

Go's specification gives the result of slicing a slice or a typed string the
operand's own type, so replacing `x[:]` with `x` keeps the type and the
value.

## Near Misses

These do not report, and each has a fixture: arrays, including digest arrays
returned by `sha256.Sum256`, defined array types, pointers to arrays, partial
slices such as `s[1:]`, `s[:2]` and `s[0:]`, `s[:len(s)]`, three-index
slices, constant strings and string literals, and type parameters constrained
to slices or to strings and byte slices. Positive fixtures also cover a concrete
slice inside a generic function, an instantiated generic slice type, and a
comment inside a parenthesized operand, where the fix is kept.

## False-Positive Boundary

A report is an expression whose removal leaves the program unchanged. Type
parameters are skipped even when every type in the set is a slice, so the
rule never reasons about type sets. Constant strings are skipped because
slicing makes the expression non-constant, and removing the brackets could
change constant evaluation elsewhere.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories, as the catch-up queue
planned.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell slices from arrays. It visits slice expressions,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `remove-full-slice` replaces `x[:]` with the operand's source
text. The operand of a slice expression is already a primary expression, so
it needs no parentheses. The fix is withheld when a comment inside the
brackets, or between the operand and the brackets, would be lost. In a chain
such as `s[:][:]` only the innermost redundant slice is reported, so no two
fixes overlap; the next run reports what remains.

## Frequency, Cost, And Dogfood

The catch-up prototype counted 5,808 syntactic `x[:]` expressions, and 24 of
24 sampled were arrays. A read-only run of the implemented rule over the 149
modules under the private application monorepo's applications and the
reusable `go-*` modules reported nothing; 146 modules loaded with full type
information, and 3 were skipped because their packages did not type-check.
Part of that zero is existing enforcement: gocritic `unslice` already runs in
four of the applications.
The rule is preventive: it keeps the form from appearing when a value changes
from an array to a slice.

Each visited node does constant work. The focused benchmark is
`BenchmarkRedundantFullSlicePackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
