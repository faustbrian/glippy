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
sizes give `uintptr` a size of 4, it reports each call to one of the ten
functions above whose first argument is `&x.f`, or a local variable whose
only assignment is its definition from `&x.f` and whose address is never
taken, where `f` is a field whose offset in the struct that declares it is
not a multiple of 8. Promoted fields and fields reached through a pointer
are measured in the struct that declares them, as Staticcheck measures the
last field-address step. The report covers the call and names the field and
the function, with Staticcheck's message.

On a 64-bit target the rule reports nothing, so it adds no findings for a
project analysed only for 64-bit targets.

## Fixture

`internal/rulecatalog/staticcheck_sa1027_sa4028_s1010_test.go` runs the
rule on `linux/386` and `linux/amd64`. On 386 it reports Staticcheck's
fixture shapes (`&v.C` with `AddInt64` and `LoadInt64`, and an `addr`
variable used in a branch), a promoted field, a field reached through a
pointer field, a `var` declaration from `&t.C`, and the first of a
two-value definition. Near misses are the first field, a field at offset
16, a package variable in this and another package, a reassigned or
address-taken variable, a variable from a call or without a value,
`atomic.Int64` methods and 32-bit functions. On amd64 nothing is reported.

## False-Positive Boundary

A report is a field the compiler places at a non-multiple of 8 on the
analysed 32-bit target, passed to a function that requires 8-byte
alignment there, so every report panics when that call runs on that target.
The variable tracking only follows a definition that is never reassigned
and never has its address taken, so the address cannot change.

Missed cases, documented as limitations: a field aligned in its own struct
whose enclosing struct sits at a misaligned offset, elements of arrays and
slices, and addresses passed through other expressions. Staticcheck has the
same field-offset limit and does not check arrays and slices either.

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
with `--target=linux/386` and not without it.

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
