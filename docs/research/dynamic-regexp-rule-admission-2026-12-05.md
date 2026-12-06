# Dynamic Regexp Rule Admission, 2026-12-05

## Defect

A regular expression compiled from an HTTP request lets the client choose
what is compiled and matched. Go's `regexp` runs in linear time, so there
is no catastrophic backtracking, but compiling is not free.
`regexp/syntax` accepts a compiled program of up to about 128 MB, its
`maxSize` (`128 << 20 / instSize` instructions in
`regexp/syntax/parse.go`), and a short pattern with nested counted
repetition can expand close to that, so one request can make the process
allocate that much and spend the CPU to build it. `MustCompile` on such a
pattern also panics when it does not parse. Part of DEVELOP-6618.

## Existing Coverage

`invalid-regexp` checks constant patterns. The restriction rule
`undocumented-must-call` reports runtime `Must` calls that lack a `Panic:`
comment, whatever their arguments; it covers a `MustCompile` of a
configured pattern for a codebase that opts in. Both can report a
`MustCompile` of a request pattern.

## Contract

The rule reports `regexp.Compile`, `CompilePOSIX`, `MustCompile`, and
`MustCompilePOSIX` inside function declarations when the pattern derives
from request input, followed with the shared tracker and the sources and
propagation of `path-traversal-flow`. A value passed through
`regexp.QuoteMeta`, or any function outside `fmt`, `strings`, `path`,
`path/filepath`, and `net/url`, is not followed further.

The first version also reported every `MustCompile` of a non-constant
pattern. Review showed that it reported code that runs only at startup,
such as `func init`, helpers called from package-level initializers, and
configuration constructors, which is the rationale's own exemption, so that
form was dropped; `undocumented-must-call` already covers it as an opt-in
rule.

## Near Misses

Each has a fixture: constant patterns and constant concatenations; a
package-level `MustCompile`; `MustCompile` in `func init` over joined
keywords; `MustCompile` of a configured field; a `QuoteMeta` pattern under
`MustCompile`; a `QuoteMeta` request value under `Compile`; `Compile` with
a non-request parameter; and test files. Positives: a query value under
`Compile`, a form value under `CompilePOSIX`, a header under
`MustCompile`, and a path value under `MustCompilePOSIX`.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding with the first
version of the rule: `go-filesystem`'s `redact.indexFold` compiles
`"(?i)" + regexp.QuoteMeta(substring)`, which cannot fail, and is not a
request pattern. `go-validation` and `go-rule-engine` compile configured
patterns with `regexp.Compile` and handle the error. The request-only
contract reports nothing, so the rule is preventive.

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
