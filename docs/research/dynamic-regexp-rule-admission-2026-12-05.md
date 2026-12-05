# Dynamic Regexp Rule Admission, 2026-12-05

## Defect

`regexp.MustCompile` panics when its pattern does not parse. That is the
intended way to reject a broken constant at startup, and the wrong way to
handle a pattern built at run time, where a bad configuration value or
request takes down the goroutine or the process. A pattern taken from an
HTTP request also lets the client choose what is compiled: Go's `regexp`
runs in linear time, so there is no catastrophic backtracking, but a large
or deeply repeated pattern still costs memory and CPU to compile and run.
Part of DEVELOP-6618.

## Existing Coverage

`invalid-regexp` checks constant patterns. The restriction rule
`undocumented-must-call` reports runtime `Must` calls that lack a `Panic:`
comment, whatever their arguments; it is opt-in and documentation-based, so
it does not cover the default-reachable case. Both can report the same call.

## Contract

The rule reports, inside function declarations:

- `regexp.MustCompile` and `MustCompilePOSIX` whose pattern is not a constant
  and is not a concatenation of constants and `regexp.QuoteMeta` results,
  which always parse; and
- `regexp.Compile` and `CompilePOSIX` whose pattern derives from request
  input, followed with the shared tracker of `path-traversal`. A value
  passed through `regexp.QuoteMeta` is not followed further.

Package-level variables run once at startup and are not reported.

## Near Misses

Each has a fixture: constant patterns and constant concatenations; a
package-level `MustCompile`; a `QuoteMeta` pattern under `MustCompile`; a
`QuoteMeta` request value under `Compile`; `Compile` with a non-request
parameter; and test files.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: `go-filesystem`'s `redact.indexFold` compiles
`"(?i)" + regexp.QuoteMeta(substring)`, which cannot fail. Concatenations of
constants and `QuoteMeta` results are now accepted, and there are no
findings. `go-validation` and `go-rule-engine` compile configured patterns
with `regexp.Compile` and handle the error.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the callee and constants. It visits function
declarations, skips test files, generated files, and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Replacing `MustCompile` with `Compile` needs an error path.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
