# Ineffectual Directive Admission, 2026-12-05

## Defect

The Go toolchain recognizes a directive only when `//go:` starts the line
comment with no space after the slashes. A space or tab turns the directive
into an ordinary comment, and the toolchain drops it without a word:

```go
// go:noescape
func x86extensions() (bmi1, bmi2 bool)
```

The function above, from `github.com/klauspost/compress` v1.18.5 to v1.20.2
in the local module cache, carries an escape annotation that is not in effect.
The same mistake silently disables `//go:linkname`, `//go:noinline`,
`//go:embed`, and `//go:generate`. This ports Staticcheck's SA9009 for
DEVELOP-6525.

## Existing Coverage

`invalid-directive`, in the default `correctness` preset, adapts the
standard directive analyzer, which validates `//go:debug` placement. It never
sees a spaced directive, because the toolchain does not treat one as a
directive. No other Glippy rule reports it.

## Contract

The report extends `invalid-directive` instead of adding a rule, because it
is the same defect class: a directive the toolchain will not honor. The
adapted analyzer runs the standard directive analyzer unchanged and then
reports each line comment that starts in the first column, has whitespace
after `//`, and then reads `go:` and a lowercase directive name ended by
whitespace or the end of the comment. The report has its own message key,
`ineffectual-directive`, and links the compiler directive documentation.

Staticcheck accepts any lowercase letter after `go:`. Glippy also requires
the name to end at whitespace or the end of the comment, because Glippy's own
source wrapped the prose "such as go:generate." onto a line starting with
`// go:generate.`, which Staticcheck reports. The narrower contract keeps
every case in Staticcheck's test data.

## Near Misses

These do not report, and each has a fixture taken from Staticcheck's SA9009
test data or added: a trailing comment such as `import _ "unsafe" //
go:linkname`, block comments with or without a space, indented line
comments, `// go: probably just talking about Go`, a capitalized name, a
comment indented inside a function body, a correct directive, and wrapped
prose ending in `go:generate.`.

## False-Positive Boundary

Prose that wraps so that a line starts with a lowercase name after `go:` and
then a space, such as `// go:embed patterns are relative`, is reported.
That shape is rare, a scan of the module cache found none outside test data,
and a suppression or rewrapping clears it.

An indented spaced directive, such as `\t// go:embed static` inside a `var`
block, is not reported, as in Staticcheck, although the toolchain honors an
indented directive written without the space.

## Tier, Generated Files, Versions, And Suppressions

The report shares the `invalid-directive` adapter: syntax-tier, file-local,
generated files skipped, Go 1.25 and later, and ordinary suppressions.
Staticcheck reports spaced directives in generated files; Glippy does not,
like every rule that skips generated files.

## Fix

No fix is offered. Removing the space activates a directive the program has
never run with, such as `//go:linkname` or `//go:noinline`, which can change
linking, escape analysis, or generated code, so it is a reviewed change.

## Frequency, Cost, And Dogfood

A read-only run of the rule and of Staticcheck SA9009 over the applications
under the monorepo's `apps` directory and every `golib` module found no hits,
and a text scan of all 18,238 Go files there found no candidate. Outside
test data, a scan of the local module cache found two shapes: the
`klauspost/compress` defect above, which the rule reports, and Glippy's
wrapped prose, which it does not.

The check does constant work per comment and runs inside the existing
adapter, so no separate benchmark is added.

## Compatibility

`invalid-directive` is in the default `correctness` preset, so projects that
enable it see the new reports without opting in. Each one is a directive that
was never in effect.
