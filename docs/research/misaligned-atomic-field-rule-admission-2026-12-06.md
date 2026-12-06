# Misaligned Atomic Field Rule Admission, 2026-12-06

## Decision

Admit `misaligned-atomic-field` to the default `correctness` preset at
warning severity. It is Glippy's port of Staticcheck's SA1027, which the
parity table had marked out of scope on the grounds that mono and golib
build only for 64-bit targets. Glippy's `--target` accepts any GOOS and
GOARCH, including 32-bit ones, so the check is reachable and belongs in
Glippy.

## Defect And Sources

The `sync/atomic` documentation says: "On ARM, 386, and 32-bit MIPS, it is
the caller's responsibility to arrange for 64-bit alignment of 64-bit words
accessed atomically via the primitive atomic functions (types Int64 and
Uint64 are automatically aligned). The first word in an allocated struct,
array, or slice; in a global variable; or in a local variable (because on
32-bit architectures, the subject of 64-bit atomic operations will escape
to the heap) can be relied upon to be 64-bit aligned." On those targets a
misaligned operand makes the call panic at run time.

A field whose offset in its struct is not a multiple of 8 under the 32-bit
sizes is never aligned, because the struct itself is at most 8-byte
aligned. Staticcheck v0.8.2 (`staticcheck/sa1027`) reports exactly that:
the address of such a field passed to `AddInt64`, `AddUint64`,
`CompareAndSwapInt64`, `CompareAndSwapUint64`, `LoadInt64`, `LoadUint64`,
`StoreInt64`, `StoreUint64`, `SwapInt64` or `SwapUint64`, when the
platform's `uintptr` is 4 bytes.

## Contract

The rule is a package rule on the types tier. When the package's type
sizes give `uintptr` a size of 4, it reports each call to one of the
fourteen 64-bit functions (`Add`, `And`, `Or`, `CompareAndSwap`, `Load`,
`Store` and `Swap` for `Int64` and `Uint64`) whose first argument is
`&x.f`, or a local variable whose only assignment is its definition from
`&x.f` and that is never reassigned, assigned by a range clause or
address-taken, where the field `f` is at an offset that is not a multiple
of 8.

The offset is counted from the start of the variable, or of the last
pointer dereference. The rule assumes that start is aligned, as Staticcheck
does. The `sync/atomic` documentation only guarantees that for the first
word of a variable or allocation, so a pointer into the middle of an
allocation can break the assumption. It is the sum of the
field offsets along the whole path: embedded structs, explicit field
selectors and constant indexes into arrays, restarting at zero at every
explicit or implicit pointer dereference and at a slice element's backing
array. An index that is not a constant into elements whose size is not a
multiple of 8 makes the offset unknown, and the call is not reported. So
does a field before the selected one, or an element, whose size depends on
a type parameter, because the target's type sizes cannot measure it. The
report covers the call and names the field and the function, with
Staticcheck's message.

On a 64-bit target the rule reports nothing, so it adds no findings for a
project analysed only for 64-bit targets.

## Fixture

`internal/rulecatalog/staticcheck_sa1027_sa4028_s1010_test.go` runs the
rule on `linux/386` and `linux/amd64`. On 386 it reports Staticcheck's
fixture shapes (`&v.C` with `AddInt64` and `LoadInt64`, and an `addr`
variable used in a branch), `OrInt64` and `AndInt64`, a field reached
through a pointer field, a field of an embedded struct that sits at offset
4, a field of another package's variable, a package variable's field, the
second element of an array and of a pointer to an array, a misaligned field
of an element whose size is a multiple of 8 under an index that is not a
constant, a `var` declaration from `&t.C`, and the first of a two-value
definition. Near misses are the first field, a field at offset 16, the
promoted field `&o.C` of `struct{ flag bool; T }`, which sits at offset 16,
an explicit selector chain that adds up to 16, the first array element,
an unknown index into 20-byte elements, a type-parameter slice, package
variables, a package-level address variable, a reassigned, range-assigned
or address-taken variable, a variable from a call or without a value,
`atomic.Int64` methods and 32-bit functions. Generic structs whose
earlier field is a type parameter, an array of one, or a struct holding
one, and a slice of a generic struct indexed by a variable, are not
reported; they used to crash the rule. On amd64 nothing is reported.

## False-Positive Boundary

A report is a field the compiler places at a non-multiple of 8 from the
start of its variable or of the last pointer dereference on the analysed
32-bit target, passed to a function that requires 8-byte alignment there.
When that start is aligned, as it is for a variable and for a pointer to
the start of an allocation, every report panics when the call runs on that
target. A pointer into the middle of an allocation, such as `p := &arr[1]`
followed by `&p.C`, can make a report wrong in either direction; this is
the same assumption Staticcheck makes, and it is documented as a
limitation. The variable tracking only follows a local definition that
is never reassigned and never has its address taken, so the address cannot
change.

Staticcheck measures the offset only within the struct that declares the
field. It therefore reports `&o.C` above, which is aligned, and misses a
field that is aligned in its own struct but whose enclosing struct sits at
offset 4. Glippy counts the whole path, so it differs from Staticcheck in
both directions, and only where Staticcheck is wrong. Missed cases,
documented as limitations: bare array and slice elements, unknown indexes
into elements whose size is not a multiple of 8, package-level address
variables, and addresses passed through other expressions.

## Hit Run

A read-only run with `--target=linux/386` over the Go modules under
`~/Developer/mono/apps` and the local `~/Developer/golib` `go-*` modules
on 2026-12-06 reported nothing. It covered the 10 Go modules under
`~/Developer/mono/apps` at `ae64a43e27` and 253 local `~/Developer/golib`
module directories, including nested modules. Twenty of them have packages
that do not type-check for `linux/386`, mostly because they assign
constants such as `math.MaxInt64` or `1 << 32` to `int` or `uint`; those
packages are skipped as ill-typed, which is expected for code that only
targets 64-bit platforms. A probe module with an `int32` field before an
`int64` field passed to `atomic.AddInt64` reports through the command line
with `--target=linux/386` and not without it. After the offset was changed
to count the whole field path, the run was repeated with
`--target=linux/386` on go-queue and go-telemetry, the only modules in
either tree that call the 64-bit `sync/atomic` functions, and it still
reported nothing.

## Preset

Every report panics on the analysed target when the call runs, so the rule
meets the `correctness` bar. It reports nothing unless a 32-bit target is
analysed, so the default preset stays quiet for 64-bit projects.

## Compatibility

A new rule in the default preset. Projects that analyse only 64-bit
targets see no change; a project that adds a 32-bit target sees new
findings only for real misalignments. It ships in a minor release.

## Cost

One walk of each target file per package, only for 32-bit targets, plus
one walk per file to collect single-assignment address variables.
