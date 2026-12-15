# Blank Import In Library Rule Admission, 2026-12-04

## Defect

A blank import exists only for the imported package's side effects:

```go
package store

import _ "github.com/jackc/pgx/v5/stdlib"
```

When a library package does it, every program that imports the library
links in and runs that registration, and the dependency is invisible where
the program is assembled. Go Code Review Comments
([Import Blank](https://go.dev/wiki/CodeReviewComments#import-blank)) and the
Google Go Style Guide
([Import blank](https://google.github.io/styleguide/go/decisions#import-blank-import-_))
keep blank imports in package `main` and in tests. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) ranks it 13th and
places it in the restriction group: moving a registration is a design change,
and several of our libraries own theirs deliberately.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept blank imports anywhere.
Staticcheck ST1019 reports duplicate imports only. No Glippy rule covers it.

## Contract

The rule reports, at the import spec, every `import _ "path"` in a file whose
package is not `main` and whose base name does not end in `_test.go`. The
blank imports of `embed`, which `//go:embed` directives require, and
`unsafe`, which `//go:linkname` directives require, are always allowed;
neither package has side effects. Build constraints are not evaluated, so a
tool-pin file guarded by `//go:build tools` is reported, which points to the
`tool` directive Go 1.24 added to `go.mod`.

## Near Misses

These do not report, and each has a fixture: package `main`, in-package and
external test files, `import _ "embed"`, `import _ "unsafe"` beside a
`//go:linkname` directive, named imports, and dot imports.
Files that only resemble tests, such as `testing.go` or `test_helpers.go`,
do report.

## False-Positive Boundary

Every report is a blank import outside `main` and tests, so within the
contract there are no false positives. Whether a library may own a
registration, such as a decoder package that exists to register image
formats or a template that needs embedded time zone data, is a design
decision; such packages need a reasoned suppression. Because of that, the
rule is a restriction a repository opts into, not part of a curated preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax: the package clause, the file name, and the
import specs. It visits each file once, runs regardless of type errors as
syntax rules do, skips generated files, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered. Moving a registration to package `main` changes every
program that relies on it.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported 13 production imports in the
monorepo and 3 in golib, matching the survey's 13 / 3:

- `time/tzdata` in 8 templates and booking adapters of two applications, which
  embed zone data so time zone conversion works in minimal images;
- `github.com/jackc/pgx/v5/stdlib` in three non-test `testpostgres` helper
  packages and two `bootstrap` migrate commands; and
- `image/gif`, `image/jpeg`, and `image/png` in go-barcode's `imagedecode`,
  which exists to register those decoders.

All are real instances of the guideline and deliberate registrations. None
is a defect.

The rule does constant work per import spec. The focused benchmark is
`BenchmarkBlankImportInLibrarySyntax`.

## Compatibility

This is a new opt-in restriction rule and does not change the default preset
or any existing rule, so it is a minor change.
