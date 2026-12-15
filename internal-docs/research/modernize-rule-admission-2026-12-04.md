# Modernize Adapter Admission, 2026-12-04

## Defect

Newer Go releases add simpler forms for common code, and code written before
them keeps the old forms long after the module's Go version allows the new
ones:

```go
for i := 0; i < n; i++ { ... }            // range n, Go 1.22
wg.Add(1); go func() { defer wg.Done() }() // wg.Go, Go 1.25
var target *fs.PathError; errors.As(err, &target) // errors.AsType, Go 1.26
sort.Slice(s, func(i, j int) bool { return s[i] < s[j] }) // slices.Sort
```

spf13's go-skills playbook (`go/SKILL.md`, `go/references/language.md`,
`stdlib.md`, `testing.md`) asks for the modern forms the module floor
allows, and the [expert guidance survey](go-expert-guidance-2026-12-04.md)
ranks a `modernize` adapter 19th: it wraps the upstream analyzers the way
Glippy already wraps `buildtag` and `stdversion`, instead of porting each
modernization as its own rule.

## Existing Coverage

The compiler and `go vet` accept the old forms. The upstream
`golang.org/x/tools/go/analysis/passes/modernize` suite runs through
golangci-lint in four applications on the monorepo floor. No Glippy rule
covers it.

## Contract

`modernize` runs every analyzer in the upstream `modernize.Suite` pinned by
Glippy's `golang.org/x/tools` version, as one composite analyzer through
Glippy's typed adapter. Each diagnostic is the upstream diagnostic, with the
upstream analyzer's name as its message key and its documentation anchor as
help. Each upstream analyzer reports only forms the file's Go version
supports. The suite leaves out `bloop`, `fmtappendf`, `appendclipped`, and
`slicesdelete`, which upstream considers able to change behavior or results.

## Fixes

Every upstream suggested edit is offered as the suggestion fix
`modernize-<analyzer>`, and only the first fix of a diagnostic is offered.
`omitzero`'s second fix, replacing `omitempty` with `omitzero`, changes JSON
encoding; offering it beside the first made `--fix-suggestions
--fix-unsafe` see two authorized fixes for one diagnostic and abort the run,
so it is not offered. Upstream fix messages embed identifiers, so the
composite gives each fix a stable message the adapter maps. A fix whose
edits reach another file, such as an `atomictypes` change whose uses sit in
other files, is dropped and its diagnostic kept, because a native fix edits
one file.

An `atomictypes` fix for a package-level variable or struct field is dropped
too.
Upstream skips those when the package has files excluded by build
constraints, because a use there would stop compiling; Glippy's pass does not
see excluded files or the package's tests, so it never offers that
conversion. Upstream fixes add imports with their own text edits, so two
fixes in one file that each add an import insert at the same offset and
conflict, so neither applies until one is applied by hand.

## Facts And Dependencies

Only `newexpr` declares facts: it marks functions of the form
`func f(x T) *T { return &x }` so callers in other packages can use
`new(x)`. A dependency package runs the suite only when its source parses to
a function whose body is exactly `return &x`, or fails to parse; that
syntactic predicate over-approximates the typed condition, so no fact is
lost. A test checks that a dependency's new-like function makes a caller
report.

## Near Misses

These do not report, and each has a fixture: code already in the modern
form, a counting loop with a step other than one, and `errors.As` in a
Go 1.25 module, where `errors.AsType` is not available.

## Tier, Group, Generated Files, Versions, And Suppressions

The rule needs the typed tier. It joins the opt-in `migration` group, as the
survey recommends and the compatibility policy requires for migration
policy. It skips generated files and packages with type errors, supports
Go 1.25 and later, follows each file's Go version through the upstream
analyzers, and honors ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application codebase's `apps`
and the local `go-*` checkouts reported 301 production diagnostics in the
monorepo and 750 in golib, plus 2,108 and 1,951 in tests, with no module
failing to analyze. The survey's 257 / 1,111 upper bound counted only the
go-skills subset. The largest production groups are `errors.As` to
`errors.AsType` (237), `maps.Copy` loops (160), redundant embedded field
types in literals (122), `slices.Contains` loops (93), `strings.SplitSeq`
ranges (74), counting loops (66), and backward loops (49); `WaitGroup.Go`
has 10 and `slices.Sort` 6. All are real instances of the modern-form
guidance.

The `omitzero` analyzer found 15 production `time.Time` or struct fields
tagged `omitempty`, which encoding/json never omits, so zero values encode
as `"0001-01-01T00:00:00Z"`. Whether any reader treats that field's presence
as meaningful is unconfirmed, so they are recorded as suspicions on
DEVELOP-6419 rather than filed as defects.

The composite runs 26 analyzers over one shared inspector and type index per
package, and dependency packages run only when the `newexpr` predicate
matches. The adapter's existing package benchmarks cover the shared typed
scheduling.

## Compatibility

This is a new opt-in rule in the migration group and does not change the
default preset or any existing rule, so it is a minor change. Upgrading
`golang.org/x/tools` can add analyzers to the suite; that change goes through
the ordinary dependency review.

## Fix Alternatives And Package State, 2026-12-13

DEVELOP-6723 re-checked the two recorded fix gaps.

Every upstream fix is now offered. The Fixes section above dropped
`omitzero`'s second fix because two authorized fixes on one diagnostic
aborted the run. Since then the fix engine reports such a diagnostic as
ambiguous instead: `fix.Select` applies neither fix and returns an
`ambiguous` rejection for each, and the LSP offers one code action per
fix that the enabled fix classes allow. Glippy therefore supports
alternatives. Each upstream fix keeps a stable message built from its
analyzer and upstream index, so a fix dropped for reaching another file
does not rename the next one. In the pinned suite only `omitzero`
offers a second fix. It is offered as `modernize-omitzero-replace` with
unsafe safety, because upstream marks it as a behavior change:
encoding/json then omits zero values it used to encode.
`--fix-suggestions` alone applies `modernize-omitzero`, which removes
`omitempty`, and `--fix-unsafe` alone applies
`modernize-omitzero-replace`. With both flags the two fixes are
ambiguous, so a batch run applies neither and reports both.

An alternative a future suite adds must be declared in
`modernizeAlternativeFixes`, or the adapter fails the run with an
undeclared suggested fix. A test runs every suite analyzer over the
pinned x/tools module's own modernize testdata and fails when any
diagnostic offers more fixes than that table declares, so an upgrade
that adds one fails the tests first. Fixtures apply both `omitzero`
fixes and type-check the result.

The `atomictypes` fix for a package-level variable or struct field stays
dropped, and the diagnostic is kept. This is a sound boundary for two
reasons. First, a native fix cannot edit another file: `rules.Edit` has
only a range and new text, a fix belongs to one diagnostic in one file,
and the adapter converts every edit against that file, so a conversion
whose uses sit in other files cannot be represented. Second, a fix whose
edits stay in one file still depends on files the pass does not see.
Glippy's typed pass sets no `IgnoredFiles`, so files excluded by build
constraints are invisible, and in-package test files are outside the
non-test variant and are not loaded at all unless tests are requested.
A test that assigns `hits = 0` stops compiling once `hits` becomes an
`atomic.Int64`. A fixture pins that case, and removing the guard makes
it and the build-constraint fixture fail.
