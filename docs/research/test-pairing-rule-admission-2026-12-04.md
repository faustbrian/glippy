# Test Pairing Rule Admission, 2026-12-04

## Defect

Projects that keep each source file's tests in a file of the same name, as
Tit Petric's splint enforces, see untested code by a missing pair. Coding
agents in particular add `export.go` with new behavior and no
`export_test.go`. No compiler or vet check notices. DEVELOP-6491 tracks the
Glippy equivalent.

## Existing Coverage

Coverage tools measure executed statements, not where tests live, and need
a test run. No Glippy rule looks at test file layout.

## Contract

`test-pairing` is a restriction rule, selectable only by exact ID. It reports
a non-test file `foo.go`, at its first function with a body, when:

- the file declares at least one function or method with a body; and
- no `foo_test.go` exists in the same directory in any build configuration,
  whether it belongs to the package or to its external test package; and
- the base name matches no `exclude-files` pattern, in `path.Match` syntax.

Files that only declare types, constants, variables, or body-less functions
have nothing to test and are not reported. Anchoring at the first function
lets a changed-code run report a function added to a file that had none; a
changed-code run cannot report an unchanged file whose test file was
deleted. Directories are excluded with an ordinary `[[lint.overrides]]`
entry.

## Engine Extension

Production files belong to the ordinary package, whose syntax holds no test
files, so a package rule could not see them. The package-wide rule context
now also reports whether the load included test variants and, when it did,
every `_test.go` path that any loaded variant lists, compiled or excluded by
build constraints, in the package's directories. The load result records
whether every test variant was loaded, because a package without test files
and a load that could not see them otherwise look the same. A `file=` query,
which editor sessions and runs on explicit files use, loads only the
variants that compile the queried file and never the external test package,
so it does not count; the rule then reports nothing rather than reporting a
file whose test lives in the external test package. The decision is per
load, so a run that mixes package patterns with an explicit file, such as
`./... cmd/main.go`, reports nothing for any package. Deciding per package
would need to know which pattern matched each package, which go/packages
does not report. Test file lists and the test flag were already part of the
package cache identity, so adding or removing a test file invalidates cached
results.

## Near Misses

Each has a fixture: a pair in the same package, a pair in the external test
package, a pair excluded by a build constraint, a file with only types,
constants, and a body-less function, a documentation file, an excluded
`*_string.go` file, a generated file, a suppressed file, a load without
tests, and `file=` queries for a file paired through the external test
package and for an unpaired file. An invalid `exclude-files` pattern fails
the analysis.

## False-Positive Boundary

A report means the named test file is absent from every loaded variant's
file list. On the read-only run below, none of the 786 reported files had a
test file of the same name on disk.

## Preset, Tier, And Exclusions

The rule is a restriction rule, so no profile or preset enables it. It runs
at the types tier as a package-wide rule, skips generated files and packages
with type errors, and honors ordinary suppressions.

## Fix

No fix is offered. Writing the test is the fix.

## Frequency, Cost, And Dogfood

With `exclude-files = ["doc.go", "*_string.go"]`, a read-only run reported
224 files across the ten Go applications in the private monorepo and 562
across the 93 golib modules, 96 of them in Glippy itself. Most hits are
files whose tests live in a differently named file, which is the convention
the rule exists to enforce, so the counts measure adoption cost, not
defects. One golib module failed to type-check under its committed workspace,
which is filed separately.

Each package costs one pass over its files' top-level declarations and one
map lookup per file; indexing test files costs one pass over the loaded file
lists.

## Compatibility

This is a new opt-in restriction rule. The package-rule context gains an
accessor, and the load result gains a field; no existing rule, default, or
output changes, so it is a minor change.
