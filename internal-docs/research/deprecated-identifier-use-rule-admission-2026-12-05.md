# Deprecated Identifier Use Rule Admission, 2026-12-05

## Defect

A paragraph that starts with `Deprecated: ` in a doc comment retires an
API and usually names its replacement:

```go
import "strings"

func Heading(s string) string { return strings.Title(s) }
```

`strings.Title` has been deprecated since Go 1.18 because its word
boundaries mishandle Unicode punctuation. The compiler and `go vet` ignore
the notice, so callers keep the old API until it is removed or its known
defect bites. This is Staticcheck SA1019, one of the parity gaps tracked in
DEVELOP-6525.

## Existing Coverage

`deprecated-ioutil` reports each use of the `io/ioutil` functions, and
`empty-deprecation-notice` reports notices without text. No Glippy rule
reports uses of other deprecated identifiers or packages.

## Contract

The rule reads every package in the load, including the standard library
and other modules, and records each object and package whose doc comment
holds a `Deprecated: ` paragraph, following Staticcheck's fact collector:

- the notice is the first paragraph of the comment text, split at blank
  lines, that starts with `Deprecated: `, joined onto one line;
- a `const`, `var`, or `type` group's doc comment marks every name in the
  group, and a spec's own doc comment marks its names;
- functions, methods, struct fields, and interface methods are marked by
  their doc comments, while trailing line comments, anonymous struct types,
  and declarations inside functions are not read; and
- a package is marked by any file's package doc comment, except `syscall`,
  whose constants such as `SIGKILL` have no portable replacement.

It then reports, in each target file:

- an import of a deprecated package, at the import path;
- a selector whose object is deprecated, at the selector, or at the
  selected name in a method expression such as `T.M`; and
- a key of a struct literal whose field is deprecated.

A method or field of an instantiated generic type is matched through its
origin declaration. A use is not reported when the object belongs to the
package itself, when the user is the package's internal or external test
package or the generated test main, or when the use sits inside a function
that is itself deprecated.

A standard-library deprecation is reported only when the rule knows the Go
version that deprecated it, from a table derived from Staticcheck's
`knowledge.StdlibDeprecations`, and the file's Go version has reached it.
The file's version is the later of the module's go directive and the file's
`//go:build` version. Unknown standard-library deprecations are skipped, as
Staticcheck does, because the target may predate them. The message follows
Staticcheck's wording, including when an alternative became available.

## Staticcheck Comparison

The fixture follows Staticcheck's SA1019 test data: deprecated package
imports under every import form, a deprecated struct field in a literal
next to an identically named field that is not deprecated, map literals,
the package's own deprecated field used from its code and from internal
and external tests, generic methods and generic struct literal keys, and
`io/ioutil` reported at its import only, because its functions are not in
the version table. The `go1.8` standard-library file is ported as written,
and every one of its expected messages fires at Go 1.25: package-level
selectors, a field read through a pointer, the interface method
`driver.Conn.Begin`, the pointer method `Transport.CancelRequest` through a
pointer, the "no longer" message for `http.ErrWriteAfterFlush`, and nested
closures inside a deprecated function. The fact collector's test data
supplies a dependency package with a notice in the middle of a doc comment,
`var` and `type` groups marked by their group comment, and a `var` after a
deprecated one that is not marked. The `go1.3` and `go1.4` files are
skipped, because the rule only runs on Go 1.25 and later, where every
deprecation they cover has long applied. Each line Staticcheck v0.8.2
reports on the fixture is reported at the same position.

The rule also reports uses Staticcheck misses, each with a fixture:

- a promoted field, such as `zip.File`'s `CompressedSize`, because
  Staticcheck names it after the outer type and so misses its table entry;
- a pointer method called on a value, such as `FileHeader.ModTime`, for the
  same reason;
- a field of a generic struct whose type uses the type parameter, the case
  Staticcheck issue 1215 leaves open;
- keys in a struct literal whose type is elided inside a slice literal,
  including elided `*T` elements; and
- package-level uses that follow a deprecated function in the same file.
  Staticcheck resets its enclosing-function marker only once per file, so
  it treats every later top-level declaration as inside that function.

Messages name promoted fields and methods after the type that declares
them, so the fixture's `o.D` on `external.Outer` reads
`(example.com/app/external.SD).D` where Staticcheck prints
`(example.com/app/external.Outer).D`. Methods of generic types use the
declaration, such as `S[T]`, where Staticcheck prints the instantiation.
The trailing space Staticcheck leaves after a notice that ends its comment
is trimmed.

SA1019 itself reports in generated files and exempts only the protobuf
import that `protoc-gen-go` writes. Glippy does not check generated files
at all, so that exemption is not needed.

## Near Misses

These do not report, and each has a fixture: the package's own deprecated
field, its use from internal and external tests, a deprecated call inside a
deprecated function, a same-named field that is not deprecated, map literal
keys, a dot-imported deprecated function, `ioutil.ReadAll` with no table
entry, `syscall` imported for `StringByteSlice`, a mid-sentence
`Deprecated:` in prose, a `var` declared after a deprecated one, and a Go
1.26 deprecation in a Go 1.25 module. The same deprecation in a file built
only for Go 1.26 is reported. A package whose path has no dot is treated as
standard library, as Staticcheck does, so a deprecation in a local module
named, for example, `app` is reported only if the table lists it.

## False-Positive Boundary

Every report is a use of an API whose own documentation says not to use
it. A module that keeps a deprecated API on purpose, such as a successor
package that delegates to a compatibility one, needs a reasoned
suppression. Staticcheck's `//lint:ignore SA1019` and
`//lint:file-ignore SA1019` directives also waive it, since the parity
table maps SA1019 to this rule.

## Frequency And Dogfood

A read-only run over all 264 modules under the external application
codebase's applications and the reusable `go-*` modules, with tests,
reported 299 uses; Staticcheck v0.8.2 reported 86, all of which the rule
also reports. The monorepo has none. Of the 213 extra reports, 182 are lines
that Staticcheck finds too but that the modules suppress with
`//lint:ignore SA1019` or `//lint:file-ignore SA1019`, mostly successor
packages delegating to their supported compatibility API. The other 31 are
the divergences above: 16 promoted reads of `ecdsa.PrivateKey`'s raw
coordinates, which Go 1.26 deprecated, 14 keys of elided ECDSA key literals
in a test file that already suppresses SA1019 for its invalid-key
fixtures, and one interface assertion after a deprecated method. The ECDSA
uses encode, compare, or deliberately corrupt keys rather than misuse them,
so they are migrations, not defects, and no issue was filed.

## Preset

Reports call for a migration rather than signal a defect, so the rule joins
the opt-in `migration` preset with `deprecated-ioutil`, in the migration and
maintainability categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and the syntax of every loaded package, which it reads
once per run. It skips generated files, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered, because each deprecation names a different replacement.

## Compatibility

This is a new opt-in rule in the migration preset and does not change any
existing rule. It is a minor change. The version table is derived from
Staticcheck under its MIT license, recorded in `THIRD_PARTY_LICENSES.txt`.
