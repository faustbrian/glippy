# Package Layout Directories Without Go Files Admission, 2026-12-05

## Defect

`required-subpackages` reported only for a matching package that has a Go file
of its own. A matching directory without Go files is not a package, so nothing
checked it. That left out the domain-first layout: in the private monorepo, 18
of the 40 directories matching `apps/*/internal/{package}` hold no Go files,
including every bounded-context root such as application A's
`internal/<context>`, so "each bounded context must contain `domain/` and
`application/`" could not be enforced. DEVELOP-6547 tracks it.

## Existing Coverage

The [required subpackages admission](package-layout-required-subpackages-admission-2026-12-04.md)
left these directories out. The closed-layout check already reports from
descendants through directories without Go files, but each descendant
reports its own placement, not a fact about the ancestor.

## Design

A finding about the directory must anchor in exactly one package below it.
Reporting from every package below it would repeat the finding in each, up to 15
times for application A's `internal/<context>`. The anchor is the package
reached by descending from the directory into its first subdirectory, in name
order, skipping the dot, underscore and `testdata` directories the go command
ignores, until a directory holds a Go file the go command would build: not a
test file, and not named with a leading dot or underscore. A package can tell
whether it is that anchor from the listings of its own ancestors alone: the
matching directory and every directory between it and the package hold no Go
file, and each path segment is its parent's first subdirectory. No sibling
subtree has to be read.

Ancestors are checked only inside the analyzed package's module, because
import paths above a module root do not follow directories; without a
module, as in GOPATH mode, they do throughout.

The editor's workspace cache is the only cache that holds policy
diagnostics. The analyzer returns, as its result, every directory it
listed in the analysis run with a digest of what it read there: the
package subdirectory names and whether the directory holds a buildable Go
file. The editor stores that read set with each cached package and reruns
the package when re-listing any of those directories gives a different
digest or fails. Directories the analysis never listed are never read, so
an unreadable directory elsewhere in the module neither fails nor
invalidates the cache. Entries the go command ignores, such as `.idea`, do
not rerun it. A new earlier subdirectory, a Go file added to the matching
directory, or a new required subpackage therefore moves or clears the
finding.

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

- **A dead-end descent reports nothing.** Subdirectories that lead to no Go
  file the go command would build at any depth, such as empty or test-only
  ones, are passed over, so the descent ends without a package only when it
  reaches the root of another module, or a directory whose only Go files the
  build excludes. In the monorepo no matching directory reports nothing this
  way.
- **Vendor directories count.** A `vendor` directory that holds packages
  leads to a Go file like any other subdirectory, though module-mode `./...`
  excludes it, so a descent can end in a vendored package that is never
  analyzed, and then nothing is checked.
- **A Go file the build excludes still counts as a Go file.** The anchor is
  found from directory listings, so a directory whose only Go files are
  excluded by build constraints stops the descent without being a package.
- **The anchor follows the first subdirectory.** Adding an earlier
  subdirectory moves the finding to another file, so a baseline entry or
  suppression for it goes stale.
- **Unsaved editor files.** The rule reads directories on disk. An unsaved
  new Go file in a matching directory makes the directory report itself
  from the buffer while the descent still reports for it, until it is
  saved.

## Near Misses

Each has a fixture or test: a later subdirectory of the matching directory,
which does not repeat the finding; a matching package with a Go file, whose
subpackages do not report for it; an ignored underscore directory before
the first subdirectory; an underscore-named Go file on the descent, which
does not stop it; a first subdirectory with no package below it; an
ancestor above the module root; a missing ancestor directory; a read set
that names exactly the listed directories; listing digests that ignore what
the go command ignores; and an editor result that reruns after an earlier
subdirectory appears or gains a package and after the required subpackage
is added, while unreadable directories the analysis never lists leave it
cached.

## False-Positive Boundary

Every report is an exact mismatch between the configured patterns and the
matching directory's subdirectories, as for a matching package.

## Preset, Tier, And Exclusions

Unchanged: the opt-in `policy` group, selectable only by exact ID, `warn`
by default, types tier through the policy analyzer adapter.

## Fix

No fix is offered. Creating a package is a design decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten Go applications in the private monorepo with the
layout of the earlier record, each `apps/*/internal/{package}` requiring
`domain` and `application`, reported 60 findings, up from 34, each missing
subpackage exactly once. The 26 new ones come from 13 directories without Go
files, such as application B's `internal/adapter` and application A's
`internal/<context>`, each reported from its first descendant package, such as
`internal/<context>/adjustment`. Applications C, D, E and F already hold both
subpackages and report nothing. These measure adoption cost, not defects.

Each package costs one directory listing per matching ancestor and
directory between them, plus a walk of the subtrees of each earlier sibling
on the way down, memoized per analysis run, so a subtree passed over by many
packages is walked once. The editor re-lists exactly the directories the
analysis listed, once per cached package on each change check, and walks
nothing else.

## Compatibility

Layouts without `required-subpackages` are unchanged. A layout that sets it
can gain findings for matching directories without Go files. The key was
added after v1.2.0 and is unreleased, so this completes its first release
rather than widening a released boundary.

## Addendum: Package-Less Subdirectories (DEVELOP-6587)

The descent first took the first subdirectory in name order and reached no
package when that subdirectory held no Go file the go command would build and
had no subdirectories, such as an empty or test-only directory. In the external
application codebase, application D's `internal/architecture` held only a test
file, which switched off the application D layout's `closed` and
`required-subpackages` checks until a `doc.go` was added.

The descent now passes over subdirectories that lead to no Go file the go
command would build at any depth and takes the first one that does. Within
one analysis run, which constructs its own analyzer, which directories lead
to such a file is memoized by absolute path, so subtrees passed over by many
packages are walked once. A subdirectory that cannot be listed fails the
analysis. The listings of an earlier sibling's subtree are part of the
analyzer's read set, so a Go file appearing in or disappearing from it
reruns the cached package that reports for the ancestor in the editor.
Later siblings, and directories above the topmost matching ancestor, are
never read by the descent, so they are neither walked nor recorded.
