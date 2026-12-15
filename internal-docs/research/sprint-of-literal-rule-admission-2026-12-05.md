# Sprint Of Literal Rule Admission, 2026-12-05

## Defect

fmt.Sprint with one string operand returns that string unchanged, so
calling it with a string literal only wraps a value already in the source:

```go
label := fmt.Sprint("ready")
```

## Existing Coverage

This is the fmt.Sprint form of Staticcheck's S1039. Glippy's
`unnecessary-format` covers the fmt.Sprintf form, a constant format with no
directives, and does not look at fmt.Sprint, so before this rule no Glippy
rule reported the shape. gofmt's `-s` simplification and the gopls
modernize analyzers adapted as the `modernize` rule do not report it.

## Contract

The rule reports a call to the standard library `fmt.Sprint`, through any
import name or a dot import, whose only argument is a string literal,
interpreted or raw, possibly in parentheses. These are Staticcheck's
conditions. String variables and constants are not reported, because, as
Staticcheck notes, `fmt.Sprint(s)` is sometimes used to copy a substring so
a large backing string can be freed.

On Staticcheck's own test data and the extra fixtures in this change, the
rule reports exactly the fmt.Sprint calls Staticcheck reports.

## Near Misses

These do not report, and each has a fixture: a string variable, a string
constant, two arguments, a rune or integer literal, a spread argument list,
fmt.Sprintln, fmt.Sprintf (left to `unnecessary-format`), and a local
function named Sprint. A fixture runs this rule together with
`unnecessary-format` and shows that each call is reported by one rule only.

## False-Positive Boundary

Every report is a call that returns exactly its literal.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the
`style` preset with the style and performance categories, like the other
Staticcheck S1 ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve fmt.Sprint. It visits call expressions,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `use-string-literal` replaces the call with the literal. A
literal is a constant and the call is not, which matters in a few places:
two equal constants are a compile error as switch cases or map keys,
indexing or slicing a constant string out of range is a compile error
instead of a panic, and `len` of a constant string is itself a constant.
The fix is therefore offered only where a constant string behaves exactly
like the call's result: as an assigned or declared value, a return result,
a send value, an argument to a function call that is neither a built-in nor
a conversion, or a composite literal element value. Elsewhere the call is
reported without a fix. Staticcheck offers its fix everywhere.

The fix is withheld when a comment inside the call but outside the literal
would be lost. When the fix leaves a qualified fmt import unused, the fix
coordinator removes it. It does not remove dot imports, so a call through
`import . "fmt"` is reported without a fix.

## Frequency, Cost, And Dogfood

A read-only run of the rule over the 151 Go modules of the external
application codebase and the reusable `go-*` modules reported nothing.
Packages in go-identity, go-passkey and go-scim did not type-check against
the local sibling checkouts and were skipped. A text search found one
`fmt.Sprint` of a literal, in a go-identity test behind the `integration`
build tag, which the run does not load.

Each visited call does constant work; finding the parent of a reported call
walks the file once. The focused benchmark is
`BenchmarkSprintOfLiteralPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so the new rule does
not change default output or any existing rule's findings. The curated
strict and pedantic profiles, which enable `style`, now include it. It is a
minor change.
