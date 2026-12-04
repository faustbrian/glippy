# Package Layout Rule Admission, 2026-12-04

## Defect

An agreed package layout, such as one `users.go` per domain package with
`model` and `storage` subpackages, erodes when new code lands in a new file
or a new subpackage that nobody agreed on. Written conventions do not stop
it. Tit Petric's ruleslint asserts required and optional files and
directories per package pattern, with require and deny text checks;
DEVELOP-6491 tracks the Glippy equivalent.

## Existing Coverage

No Glippy rule looks at file names or package structure.
`architecture/import-boundary` constrains imports, not layout.

## Contract

`architecture/package-layout` is a native `policy` rule configured by
`[lint.policy] package-layouts`:

```toml
[[lint.policy.package-layouts]]
pattern = "example.com/app/{package}"
required-files = ["{package}.go"]
optional-files = ["doc.go"]
subpackages = ["model", "storage"]
closed = true

[[lint.policy.package-layouts.contents]]
files = "{package}.go"
require = ["// Package {package}"]
deny = ["database/sql"]
```

The pattern uses the structural grammar of `forbidden-types`. In every file,
subpackage, and text value, `{package}` stands for the segment the pattern
captured; naming it under a pattern that captures nothing is rejected. File
and subpackage values are `path.Match` patterns without slashes, and file
patterns must end in `.go`. A `/...` pattern takes only contents entries,
because required files and a closed child set describe one package level.

For a matching package, the rule reports:

- each `required-files` pattern that matches no Go file of the package, at
  the package name of its first file;
- in a closed layout, each Go file that matches neither `required-files` nor
  `optional-files`, at its package name;
- in a closed layout, each package below a matching package whose next path
  segment matches no `subpackages` pattern, even through directories without
  Go files; that package reports itself at the package name of its first
  file, because a package's analysis cannot list its directory;
- each `contents` file that lacks a `require` text, at its package name, and
  the first occurrence of each `deny` text, at the text.

Validation rejects an invalid pattern, an empty or slash-containing name, an
invalid `path.Match` pattern, a file pattern that does not end in `.go`,
`required-files` or `closed` on a `/...` pattern, `{package}` without a
capturing pattern, a layout with nothing to enforce, `optional-files` or
`subpackages` on an open layout, a contents entry with no text or empty
text, and more than 1024 entries in any list.

## Deliberate Boundaries

- **Missing required subpackages are not reported.** ruleslint's required
  directories need a directory listing, and a package's analysis sees only
  its own sources. Reading the directory from the analyzer would leave cached
  results stale when a directory appears, because directory listings are not
  part of the cache identity. Unexpected subpackages of a closed layout are
  reported from the subpackage itself. Required subpackages are tracked in
  DEVELOP-6520.
- **Only compiled Go files count.** Test files, files excluded by build
  constraints, non-Go files, and, with cgo enabled, files that import `C` are
  neither required nor reported, matching what policy rules analyze.
- **Nothing is configured in the monorepo.** Its configuration follows in
  monorepo changes once the rule is released.

## Near Misses

Each has a fixture or unit test: a non-matching package, an allowed
subpackage and a package below it, a subpackage allowed through
`{package}`, an optional file, a required file that exists, a deny text that
does not occur, an open layout with only content checks, a `/...` contents
layout, a top-level package with no parent, and a test file standing in for
its package.

## False-Positive Boundary

Every report is an exact mismatch between the configured layout and the
package's compiled files, so it is a policy violation by construction. A
file that a build tag hides from the current configuration can be reported
as missing; such layouts need a build-independent required file.

## Preset, Tier, And Exclusions

The rule belongs to the opt-in `policy` group, which is selectable only by
exact rule ID, defaults to `warn`, runs at the types tier through the policy
analyzer adapter, analyzes generated files, and never analyzes test files,
like every policy rule (ADR 0023).

## Fix

No fix is offered. Moving code or changing the layout is a design decision.

## Frequency, Cost, And Dogfood

A read-only run on the ten Go applications in the private monorepo and the
93 golib modules used three layouts: each `apps/*/internal/{package}`
requires `{package}.go`, each application `internal/*/domain` package must
not contain `"database/sql"` or `"net/http"`, and each
`github.com/faustbrian/{package}` module root requires `doc.go`. The run
reported 7 internal packages without a file of their own name, mostly
`bootstrap`, 30 module roots without `doc.go`, and no domain package with a
denied import. These measure adoption cost, not defects; nothing is
configured in the monorepo by this change. One golib module failed to
type-check under its committed workspace, which is filed separately.

Each matching package costs one pass over its file names per pattern and
one read and substring search per selected file and text.

## Compatibility

This is a new opt-in policy rule and a new optional `[lint.policy]` key. It
changes no existing rule, default, or configuration identity for projects
that do not set `package-layouts`, so it is a minor change.
