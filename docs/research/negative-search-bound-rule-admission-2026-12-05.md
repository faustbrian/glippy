# Negative Search Bound Rule Admission, 2026-12-05

## Defect

`s[:strings.Index(s, ":")]` panics with a slice bound of -1 when `s` has no
colon, as a carrier response or header without the expected separator
does. This is the narrow, low-noise form of `unchecked-index-bound` from
DEVELOP-6616.

## Sources

The `strings` and `bytes` documentation for the `Index` and `LastIndex`
functions ("or -1 if ... is not present") and the Go specification on slice
expressions ("a run-time panic occurs" for out-of-range indices).

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports it.
`unchecked-index-bound` leaves these sites to this rule.

## Contract

Outside test files, the rule reports a low or high slice bound that is
itself a `strings` or `bytes` search call, unless an earlier `Contains`,
`ContainsRune`, `ContainsAny`, `ContainsFunc`, `HasPrefix`, `HasSuffix`,
`Count` or `Cut` call from the same package in the function has the same
arguments, written the same way or naming the same text, or an earlier
comparison tests the same search call. An `Index` or `LastIndex` search for
`""` or `nil` never returns -1 and is not reported.

## Near Misses

Each has a fixture: a search result stored in a variable first, a result
plus a constant, a `Contains` guard, a `HasPrefix` guard, `Count` and `Cut`
guards, a byte search guarded with the same text, earlier comparisons of the
same call, searches for `""` and `nil`, and a test file, where a panic only
fails the test.

## False-Positive Boundary

A search call used directly as a bound states nothing about why the
separator is present. Code whose input format guarantees it is still
reported; `strings.Cut` or a stored, checked result states the guarantee.
In the corpus every such site was a variable, which goes to the opt-in rule.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports outside test files, so the rule is
preventive. The first form of the rule, which also followed variables and
read test files, reported 33 sites, 28 in tests and 5 production sites that
rely on the input format; those are classified in the
`unchecked-index-bound` record, which now reports them.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load
in that checkout because of in-progress cross-module changes.

The latest read-only run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and
reported one production site: `id[:strings.IndexFunc(id, unicode.IsNumber)]`
in Glippy's `tools/staticcheckparity/config.go`, added since the earlier
run. It is not a defect: every id comes from the pinned Staticcheck check
table, and every check ID there contains a digit. The site is the narrow
shape the rule targets, an unchecked search as the bound itself, and would
panic as soon as an ID without a digit reached it, so the rule stays
preventive at one site in 268 modules.

## Preset

The rule joins the `suspicious` preset: a search call used directly as a
slice bound panics on every input without the separator.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the `strings` and `bytes` calls. It reads whole
files, skips generated files, test files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. What a missing separator should do is a program decision.
