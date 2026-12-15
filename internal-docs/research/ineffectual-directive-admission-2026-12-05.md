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

An indented spaced directive was not reported at first, as in Staticcheck;
the 2026-12-07 extension below reports the ones that name a known directive.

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
under the codebase's `apps` directory and every `golib` module found no hits,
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

## Extension For gocheckcompilerdirectives, 2026-12-07

golangci-lint's gocheckcompilerdirectives reports two more shapes the
toolchain ignores without a word, and DEVELOP-6749 adds both to
`invalid-directive`.

### Unknown Directive Names

A `//go:` line comment whose name the toolchain does not know is an ordinary
comment to it. The compiler maps unknown names to no flag, and the go command
and `go/build` look only for their own names, so `//go:embedd static`
leaves the variable empty and `//go:noinlin` lets the function be inlined.
The new report has the message key `unknown-directive`:

```go
//go:embedd static
var static embed.FS
```

A comment counts when its text starts with `//go:` and a non-empty name,
which runs to the first space or tab. The comment may sit at any column,
because the toolchain honors indented directives. Known names are the
gocheckcompilerdirectives list, which its author built from the Go source,
checked against the Go 1.27 source: the compiler's pragmas, the cgo
directives, `build`, `debug`, `embed`, `fix`, `generate`, `linkname`,
`wasmimport`, and `wasmexport`, plus `registerparams` and `linknamestd`,
which the compiler accepts, and `binary-only-package`, which `go/build`
recognizes. gocheckcompilerdirectives also lists `notinheap`, which the
compiler no longer recognizes, so Glippy reports it as unknown; a fixture
covers it. gocheckcompilerdirectives checks a name only when a space follows
it, so it misses `//go:noinlin` on its own line; Glippy reports it. A name
added by a later toolchain is reported until the list is updated.

Near misses with fixtures: every known directive, including `//go:generate`
followed by a tab and an indented `//go:embed`; `// TODO go: is the
language`; a bare `//go:`; `//golang:embedd`; and `/*go:embedd*/` in a
block comment, which the toolchain never reads as a directive. The `//go:foobar`
line in Staticcheck's SA9009 test data, which Staticcheck does not report,
is now reported as unknown.

TinyGo has directives of its own, such as `//go:export`, `//go:extern`,
`//go:wasm-module`, and `//go:inline`. A file whose `//go:build` line holds
only when the `tinygo` tag is set builds only with TinyGo, so unknown names
there are not reported. The check tries every setting of the line's other
tags with `tinygo` unset, so `//go:build tinygo && wasm` is skipped while
`//go:build !tinygo`, `//go:build tinygo || linux`, and `//go:build
!windows` are still checked. A TinyGo file selected by other tags, by its
file name, or by a legacy `// +build` line alone is still reported, and the
rule documents that limitation.

### Indented Spaced Directives

A spaced directive in the first column is reported as before. An indented
one, such as `\t// go:embed static` inside a `var` block, is now reported
when three things hold: the comment has its line to itself, it lies outside
every function body and function literal, and its name is a known directive
other than `generate`. `go generate` reads its directive only in the first
column, so an indented `// go:generate` stays inert even without the space,
and a message blaming the space would mislead; a fixture covers it.
The toolchain requires a directive to be alone on its line, no directive
applies inside a function body, and requiring a known name keeps indented
prose such as `// go:embedded is prose` quiet. gocheckcompilerdirectives
reports every spaced `go:` comment followed by a space, wherever it sits;
the narrower contract keeps the earlier fixture of prose indented inside a
function body quiet. The message key stays `ineffectual-directive`.

### What Stays Out

An indented `//go:generate` with no space is not reported, although `go
generate` recognizes the directive only in the first column; neither linter
reports it. Placement and arguments of known directives other than
`//go:debug` are not checked.

### Dogfood

A read-only run over the external application codebase's Go modules, without
its two applications under heavy rework, and every module under `golib`,
266 modules in all, found no unknown or spaced directive. A text scan of the same trees found
only `build`, `embed`, `generate`, `linkname`, `noinline`, and `nosplit`,
all known, and one first-column `// go:generate.` in Glippy's own wrapped
prose, which the rule leaves alone.

### Compatibility

`invalid-directive` is in the default `correctness` preset, so projects see
the new reports without opting in. Each one is a directive the toolchain has
been ignoring.
