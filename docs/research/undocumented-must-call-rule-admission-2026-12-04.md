# Undocumented Must Call Rule Admission, 2026-12-04

## Defect

By Go convention a function or method named `Must` or `MustX` panics instead
of returning an error. At package initialization that is the intended way to
reject a broken constant. Inside a function body the input usually comes from
configuration, a request or other runtime state:

```go
func approvalDirectory(runID string) filesystem.Path {
	return filesystem.MustParsePath("approvals/" + runID)
}
```

Whether this can take down the goroutine depends on what callers pass, and
nothing at the call says why the author believed it cannot. This is the Go
form of clippy's `undocumented_may_panic_call`, which requires a
`// Panic:` comment at calls to configured panicking functions. The
[clippy catch-up review](clippy-catch-up-2026-12-03.md) planned it as a
restriction rule.

## Existing Coverage

The compiler, `go vet` and Staticcheck accept the call. Glippy's
`direct-panic` restriction rule reports only direct calls to the predeclared
`panic`, and `invalid-regexp` only reports constant patterns that fail to
compile. No rule asks for a justification at a runtime `Must` call.

## Contract

The rule reports the callee, at its source range, when a call:

- invokes a function or method, generic or not, whose name is `Must` or
  `Must` followed by an uppercase letter, digit or underscore;
- runs after initialization and does not pass its panic on by contract: it
  sits directly in a function or method body other than `init` and other than
  a function whose own name is a `Must` name, or anywhere in a function
  literal that escapes from package initialization, `init` or a `Must`
  function body, such as a registered handler, or in a goroutine started
  there;
- is a method call, or a function call with no arguments or at least one
  non-constant argument;
- does not take a `testing` package type such as `*testing.T` as its first
  parameter; and
- has no `// Panic:` comment group with an explanation that either starts on
  its own line and ends on the line above the call or above its innermost
  enclosing statement, or trails code on the line where the call or that
  statement starts. A trailing comment documents only its own line.

The explanation may follow `Panic:` on the same line or continue on the next
lines of the same comment group. Test files are excluded unless the
`include-tests` option is set, as for the other restriction rules.

## Near Misses

These do not report, and each has a fixture: package-level initializers,
including immediately called function literals and composite literals, `init`
functions, direct calls in bodies of `Must` functions and methods, constant
arguments, including named constants and constant expressions, look-alike
names such as `Mustache`, `Mustard` and `Mustx`, function-typed fields named
`MustGet`, method values that are not called, testing helpers that take
`testing.TB` or `*testing.T`, and calls documented by a `// Panic:` comment
above, on the same line, across a multi-line statement, in a block comment, or
above a composite literal field. Positive fixtures cover a call on the line
after a trailing justification, an empty `Panic:` that follows another line
mentioning `Panic:`, handlers registered from an immediately called
initializer literal and from `init`, and a goroutine started by a `Must`
function.

## False-Positive Boundary

The rule decides by name, so a function named for something other than a
panic, such as a `MustUse` predicate, is reported and needs a reasoned
suppression. Package-level function calls whose arguments are all constants
are skipped to avoid noise from literal patterns, so such a callee that reads
runtime state, such as an environment lookup by a constant key, is missed.
Calls that cannot panic by construction, such as a date built
from fields of a valid date, are reported by design: the restriction asks the
author to write that reasoning down once.

## Preset

Most reports are calls whose author can explain why they cannot panic, which
is a policy choice rather than a defect, so the rule joins the `restriction`
preset with the safety and maintainability categories and is enabled only by
exact rule ID.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve callees, constant arguments and parameter
types. It visits each file once, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The justification, or a switch to the variant that returns
an error, is an author decision.

## Frequency, Cost, And Dogfood

The catch-up prototype counted 1,816 `.Must*(` calls, mostly in tests and
package-level initialization, and one production `regexp.MustCompile` with a
non-literal argument. Its search covered only selector calls with arguments.
A read-only run of the implemented rule over the 149 modules under the
private application monorepo's applications and the reusable `go-*` modules,
146 of which loaded with full type information, reported 48 calls:

| Module | Calls | Sampled shape |
| --- | ---: | --- |
| `go-calendar` | 31 | `MustDate` and `MustLocalDateTime` built from fields of an existing valid date |
| `go-filesystem` | 5 | `MustParsePath` on joined or already valid paths, and `regexp.MustCompile` on a `QuoteMeta` pattern |
| postal application | 4 | `filesystem.MustParsePath` on a prefix joined with a run identifier |
| `go-localized` | 2 | `language.MustParse` of a tag's own `String` output |
| `go-measurement` | 2 | `decimal.MustParse` of `strconv.FormatUint` output |
| location application | 1 | `openinghours.MustDate` with a computed day |
| `go-international` | 1 | `language.MustParseRegion` of a stored region code |
| `go-oauth-server` | 1 | `netip.MustParsePrefix` over a literal list |
| Glippy | 1 | `ControlFlowContext.MustUse`, a predicate, not a panic |

One report is a naming false positive. The four postal calls depend on how
run identifiers are validated and are the reviews the rule exists to prompt.
The rest are safe by construction and need a one-line `// Panic:` comment
each. An earlier draft also reported two `go-api-query` test helpers that
fail through `testing.TB`, which led to the testing helper exclusion.

Each file costs one walk over its function bodies plus one pass over its
comments. The focused benchmark is
`BenchmarkUndocumentedMustCallPackageAnalysis`.

## Compatibility

This is a new restriction rule that runs only when enabled by exact rule ID.
It does not change any preset, curated profile or existing rule, so it is a
minor change.
