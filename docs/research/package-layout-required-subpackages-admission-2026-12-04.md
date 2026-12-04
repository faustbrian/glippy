# Package Layout Required Subpackages Admission, 2026-12-04

## Defect

`architecture/package-layout` could report unexpected subpackages of a
closed layout, but not a missing one. ruleslint's "each `{package}` must
contain `model/` and `storage/`" had no Glippy equivalent, so a domain
package could lose or never gain an agreed subpackage without a finding.
DEVELOP-6520 tracks it.

## Existing Coverage

The package-layout admission
([record](package-layout-rule-admission-2026-12-04.md)) left required
subpackages out, because a package's analysis sees only its own sources and
directory listings were not part of any cache identity that holds policy
diagnostics.

## Design

Two designs were open: list the package directory and make the listing part
of the cache identity, or derive required subpackages from the loaded
package graph. The graph depends on the load patterns: a single-file editor
load or `glippy lint ./users` does not load `./users/model`, so the same
package would pass or fail depending on what else was loaded. The rule lists
the directory instead.

The listing is read with `os.ReadDir` on the directory of the package's
first compiled file. Results that hold policy diagnostics are cached in one
place, the editor's workspace package cache. Its filesystem snapshot already
digests the Go file names of every source directory; the digest now also
covers subdirectory names, so the next analysis after a subdirectory is
created or removed reruns the cached package, and adding a non-Go file still
does not. The package directory is also listed before each analysis, and a
result whose directory changed while it ran is not cached, so a subdirectory
created mid-analysis cannot leave a stale finding behind. The persistent
analysis caches hold native and fact-bearing analyzer results only; policy
rules use no facts and are not stored there. The package session caches
loads, not diagnostics, so each check reads the directory afresh.

## Contract

`[[lint.policy.package-layouts]]` takes `required-subpackages`, a list of
directory-name patterns in `path.Match` syntax in which `{package}` stands
for the captured segment, validated like `subpackages`. For a matching
package, each pattern that matches no subdirectory is reported at the
package name of its first file:

```text
architecture/package-layout: package example.com/app/users has no
subpackage directory matching storage, as layout example.com/app/{package}
requires
```

A subdirectory satisfies a pattern with or without Go files of its own, so a
required `adapter/` may hold only deeper packages. Directories whose names
begin with a dot or an underscore, and `testdata`, never count, because the
go command ignores them, and a `required-subpackages` value that names one of
them literally is rejected, because it could never match. In a closed layout, `required-subpackages` patterns
are allowed subpackages too. Like `required-files`, the key is rejected on a
`/...` pattern, and it alone makes a layout enforceable. A directory that
cannot be listed fails the analysis rather than reporting every pattern as
missing.

## Deliberate Boundaries

- **A matching directory without Go files is not checked.** Its package does
  not exist, so there is nothing to anchor a finding in. Reporting from its
  descendants would repeat the same finding in every child package, and
  choosing one child would need the listings of its siblings in the cache
  identity. DEVELOP-6547 tracks checking such directories, which every
  bounded-context root in the monorepo's domain-first layout is.
- **Editors notice a directory change at the next analysis.** The language
  server watches Go and configuration files, so creating or removing a
  directory that holds no Go file triggers no analysis by itself; the next
  edit or watched-file change reruns the package. Watching every path would
  flood the bounded change queue.
- **An empty directory counts.** Git does not store empty directories, so a
  committed tree never holds one; a local empty directory satisfies the
  pattern until it is removed.
- **Only real directories count.** A symbolic link to a directory does not,
  as the go command does not follow one for `./...`.

## Near Misses

Each has a fixture or unit test: a required subpackage that exists with Go
files, one reached through `{package}`, one that exists without Go files of
its own, a plain file named like a required subpackage, ignored dot,
underscore and `testdata` directories, unsatisfiable literal names, a
required subpackage that a closed layout then allows, an unreadable package
directory, and an editor result whose directory changed during analysis.

## False-Positive Boundary

Every report is an exact mismatch between the configured patterns and the
package directory's subdirectories, so it is a policy violation by
construction.

## Preset, Tier, And Exclusions

Unchanged from the package-layout admission: the opt-in `policy` group,
selectable only by exact ID, `warn` by default, types tier through the
policy analyzer adapter, generated files analyzed, test files never.

## Fix

No fix is offered. Creating a package is a design decision.

## Frequency, Cost, And Dogfood

A read-only run used two layouts. On the ten Go applications in the private
monorepo, each `apps/*/internal/{package}` required `domain` and
`application`: 17 packages lacked both, 34 findings, mostly `bootstrap` and
the flat packages of `mcp`. 18 of the 40 matching directories hold no Go
files, including every bounded-context root such as `internal/forex`, and
were not checked, which is the boundary above. On the 92 golib modules, each
`github.com/faustbrian/{package}` module root required `docs` and
`internal`: 38 roots lack `internal` and none lacks `docs`. These measure
adoption cost, not defects; nothing is configured in the monorepo by this
change. go-passkey's tests do not compile under the committed workspace
(DEVELOP-6505), and go-scim and go-secret-store did not load offline in the
local checkout.

Each matching package with required subpackages costs one directory listing
per layout. The editor cache digests subdirectory names for every source
directory it already lists.

## Compatibility

This adds an optional key to an opt-in policy rule. Layouts that do not set
`required-subpackages` report exactly what they did before. The editor cache
digest change invalidates cached editor results once and changes no output,
so it is a minor change.
