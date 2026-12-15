# Struct Field Padding Rule Admission, 2026-12-11

## Defect

The compiler lays struct fields out in declaration order and pads each field
to its alignment, so a `bool` between two `int64` fields costs eight bytes.
In a type stored many at a time, as slice elements, map entries or values
allocated in a loop, that padding is paid once per value. Ordering the
fields from the largest alignment to the smallest removes it. This is part
of DEVELOP-7260.

## Sources

The Go specification on size and alignment guarantees, `go/types` `Sizes`,
and `fieldalignment` in `golang.org/x/tools`, whose optimal order this rule
reproduces without the pointer-bytes tie-break, which does not change the
size.

## Existing Coverage

`go vet` leaves `fieldalignment` out, and Glippy's `block-padding` is a
formatting rule about blank lines. `misaligned-atomic-field` covers 64-bit
atomics on 32-bit targets, not size.

## Contract

Outside test files, the rule reports a type declared with its own struct
literal, at package level or inside a function, when its size for the
analysis target is at least `minimum-saving` bytes, 8 by default, larger
than the same fields ordered with zero-size fields first, then by alignment
and size from largest to smallest. By default only types the package stores
many at a time are checked: a type used as the element of a slice or array,
or as a map key or value, also inside nested containers such as `[][]T` and
types only inference produces, or allocated with `&T{}` or `new(T)` inside a
loop, including loops inside a loop header's function literal. Setting
`all-structs` checks every struct type. The help lists the smallest order,
with blank fields shown with their type.

## Near Misses

Each has a fixture: a packed struct, a saving below the threshold, a type
only used by value outside loops, a slice of pointers, a `T{}` value in a
loop, a `structs.HostLayout` field, a struct whose padding depends on a type
parameter, an alias, a defined type reusing another struct's fields, an
instantiated generic defined type, and a test file.

Positives: slice, map value, map key and array elements, `&T{}` and
`new(T)` in range and counted loops and in a range-over-func literal, a
zero-size trailing field, an embedded field, a generic struct with a
pointer to its type parameter, a type reached only through an inferred
`[][]T`, and a type declared inside a function.

## False-Positive Boundary

The rule sees only uses inside the package, so an exported type stored by
other packages is missed unless `all-structs` is set. Reordering also
changes encoding/json output order, positional literals and binary
layouts, keeps no related fields together, and can move a 64-bit atomic
field off the first word on 32-bit targets; these are documented, and the
rule offers no fix.

## Frequency And Dogfood

A read-only run on 2026-12-11 at the default threshold finds 90 reports in
the 93 golib modules and Glippy and 33 in the ten modules of a large private
application. A random sample of 8 was checked against the source: every
size and saving is right and every type is stored in a slice, map or loop
allocation. Several are JSON or record types whose field order is also
their output order, which is why the rule is opt-in and has no fix.

## Preset

Correct struct types still waste padding, so the rule joins the opt-in
`pedantic` preset, with the category `performance`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and target sizes, so it is a package rule. It skips
generated files, test files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. Field order is part of a type's observable behavior.
