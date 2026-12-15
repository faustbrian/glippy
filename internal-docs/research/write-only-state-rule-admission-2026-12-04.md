# Write-Only State Rule Admission, 2026-12-04

## Defect

An unexported struct field or package variable can only be read by its own
package and that package's tests. When those only ever assign it, the stored
value has no effect:

```go
type client struct{ retries int }

func (c *client) fail() { c.retries++ } // nothing reads retries
```

The writes are dead, and the state often marks a feature that was never
wired up or a read that a refactor removed. This is item 6 of DEVELOP-6496.

## Existing Coverage

`unused-identifier` and Staticcheck U1000 count a write as a use, so a field
or variable that is only assigned passes both. `ineffective-assignment`
reports dead stores to local variables only, and
`ineffective-value-receiver-assignment` reports writes through a value
receiver. No Glippy rule reports package-level or field state that is
written but never read.

## Contract

The rule checks unexported package-level variables declared in non-test
files and unexported fields of package-level struct types without struct
tags, when no exported declaration exposes the struct type: other packages
can compare, hash, or reflect on values of an exposed type, which reads its
unexported fields. Packages that use cgo, detected by their link to
`runtime/cgo` because their cgo files are left out of the analyzed syntax,
and variables named by `go:linkname` are skipped. It reports one when the package and its in-package tests assign it at
least once and never read it.

A write is an assignment, increment, compound assignment, range assignment,
initializer, or composite literal element whose target is the variable or
field itself, or an element of an array value it holds. Writing through a
slice, map, or pointer reads the reference, since the caller may share the
storage. Every other
reference is a read, including taking the address, calling a method,
passing it to a function, and `_ = x`.

Reflection and value semantics count as reads of every field, through
pointers, slices, arrays, maps, and nested structs: a struct value converted
to an interface in a call argument, assignment, return, channel send, or
composite literal element, since `fmt`, encoders, and other reflection may
read it; struct comparisons, switches on struct values, and map keys of
struct type, since equality and hashing read every field; type arguments of
any generic instantiation, since generic code may compare, hash, or print
them; and conversions between struct types or through `unsafe.Pointer`.

## Near Misses

These do not report, and each has a fixture: a variable read once, a struct
used as a map key, a struct printed with `fmt`, a struct passed to
`json.Marshal`, a tagged field, fields of converted and `unsafe.Pointer`
structs, a field whose address is passed to a function, a struct sent on a
channel, placed in an `[]any`, compared with `==`, or returned as `any`,
exported fields, a field read only by a test, a benchmark sink variable
declared in a test file, a field holding a caller's map, a struct passed to
`slices.Contains` or a generic printer, fields of a type an exported function
returns, a generic struct field read through an instance, a variable named by
`go:linkname`, a variable read only by a generated file, a suppression, and a
package whose test variant has type errors.

## False-Positive Boundary

A report means no reference in the package or its tests reads the state. It
can be wrong when a read sits in a file the current build tags exclude, or
when reflection reaches a struct through a path the rule does not model,
such as a value stored in a field of interface type by another package. Held
references kept only to stop a value from being collected, or to close it
later through another path, are reported and need a reasoned suppression.

## Preset

Removing state is a refactor and the rule reports existing code, so it joins
the `restriction` preset, which is enabled rule by rule.

## Tier, Generated Files, Versions, And Suppressions

It is a package rule at the types tier and reads the in-package test variant.
Generated files are not report targets, but their reads count. It skips
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered; removing state may also remove the code that computes it.

## Frequency, Cost, And Dogfood

A read-only run over the ten applications under the monorepo's `apps` directory
and all 139 `golib` modules found 15 reports. The applications have 8: three
fields of application A's bootstrap test harness, a `titleFont` field in a
carrier template's data in application B, three dependency fields of application
C's pickup runtime that hold references nothing reads, and a test harness field
in application D. The `golib` modules have 7, among them Glippy's own
`waitgroup-misuse` `indirect` field and parser and Unicode table fields in
`go-ecma-regexp`. All are dead state and were left in place; no code was
removed.

An earlier run, before fields of exposed types were excluded, also reported
three decoded commitments in `go-verkle-tree`'s exported storage node type.
Nothing in that module reads them, so they are recorded as a suspicion on the
golib defect parent, DEVELOP-6419, in case a verification is missing.

Application E, the largest package set, takes 5.4 seconds with only this rule
selected, most of it loading types. The rule walks each package's syntax three
times and its recorded types once. The focused benchmark is
`BenchmarkWriteOnlyStatePackageAnalysis`.

## Compatibility

This is a new opt-in rule in the restriction preset and changes no existing
rule.
