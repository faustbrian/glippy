# Package Layout Directories Without Go Files Admission, 2026-12-05

## Defect

`required-subpackages` reported only for a matching package that has a Go
file of its own. A matching directory without Go files is not a package, so
nothing checked it. That left out the domain-first layout: in the private
monorepo, 18 of the 40 directories matching `apps/*/internal/{package}` hold
no Go files, including every bounded-context root such as `internal/rate`,
so "each bounded context must contain `domain/` and `application/`" could
not be enforced. DEVELOP-6547 tracks it.

## Existing Coverage

The [required subpackages admission](package-layout-required-subpackages-admission-2026-12-04.md)
left these directories out. The closed-layout check already reports from
descendants through directories without Go files, but each descendant
reports its own placement, not a fact about the ancestor.

## Design

A finding about the directory must anchor in exactly one package below it.
Reporting from every package below it would repeat the finding in each, up
to 15 times for `internal/rate`. The anchor is the package reached by
descending from the directory into its first subdirectory, in name order,
skipping the dot, underscore and `testdata` directories the go command
ignores, until a directory holds a Go file other than a test file. A
package can tell whether it is that anchor from the listings of its own
ancestors alone: the matching directory and every directory between it
and the package hold no Go file, and each path segment is its parent's
first subdirectory. No sibling subtree has to be read.

Ancestors are checked only inside the analyzed package's module, because
import paths above a module root do not follow directories; without a
module, as in GOPATH mode, they do throughout.

The editor's workspace cache is the only cache that holds policy
diagnostics. Each cached package now also records the listings of its
ancestor directories up to its module root, taken before the analysis
runs, and reruns when one changes. A new earlier subdirectory, a Go file
added to the matching directory, or a new required subpackage therefore
moves or clears the finding.

## Contract

For a layout with `required-subpackages` and a pattern without `/...`, a
matching directory that holds no Go file has each missing pattern reported
once, at the package name of the anchor's first file, with the same
message as a matching package:

```text
architecture/package-layout: package example.com/ctx/orders has no
subpackage directory matching domain, as layout example.com/ctx/{package}
requires
```

A matching directory with a Go file still reports itself, and no package
below it reports for it.

## Deliberate Boundaries

- **A dead-end descent reports nothing.** When the first subdirectory holds
  neither a Go file nor subdirectories, no package is the anchor. Choosing a
  later subdirectory would need the listings of whole sibling subtrees in
  the cache identity. In the monorepo the only such directory,
  `location/internal/architecture`, is empty.
- **A Go file the build excludes still counts as a Go file.** The anchor is
  found from directory listings, so a directory whose only Go files are
  excluded by build constraints stops the descent without being a package.

## Near Misses

Each has a fixture or test: a later subdirectory of the matching directory,
which does not repeat the finding; a matching package with a Go file, whose
subpackages do not report for it; an ignored underscore directory before
the first subdirectory; a first subdirectory with no package below it; an
ancestor above the module root; an unreadable ancestor directory; and an
editor result that reruns after an earlier subdirectory appears and after
the required subpackage is added.

## False-Positive Boundary

Every report is an exact mismatch between the configured patterns and the
matching directory's subdirectories, as for a matching package.

## Preset, Tier, And Exclusions

Unchanged: the opt-in `policy` group, selectable only by exact ID, `warn`
by default, types tier through the policy analyzer adapter.

## Fix

No fix is offered. Creating a package is a design decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten Go applications in the private monorepo with
the layout of the earlier record, each `apps/*/internal/{package}`
requiring `domain` and `application`, reported 60 findings, up from 34,
each missing subpackage exactly once. The 26 new ones come from 13
directories without Go files, such as `checkout/internal/adapter` and
`rate/internal/rate`, each reported from its first descendant package, such
as `rate/internal/rate/adjustment`. `forex`, `location`, `postal` and
`track` already hold both subpackages and report nothing. These measure
adoption cost, not defects.

Each package costs one directory listing per matching ancestor and
directory between them, and the editor lists each cached package's
ancestors once per analysis batch.

## Compatibility

Layouts without `required-subpackages` are unchanged. A layout that sets it
can gain findings for matching directories without Go files. The key was
added after v1.2.0 and is unreleased, so this completes its first release
rather than widening a released boundary.
