# Supported Go Versions

Glippy supports Go 1.25 through Go 1.27 source. The source language
is normalized to its language family, so directives such as `go 1.27.0` select
Go 1.27. Source versions older than Go 1.25 or newer than Go 1.27 fail before
formatting, analysis, or writes begin.

For a source path, Glippy selects the nearest containing `go.mod` up to the
discovered project root. If no module owns the path, it uses the project-root
`go.work`. If the selected file has no `go` directive, or neither file exists,
Glippy defaults to Go 1.27. A malformed selected module or workspace file is an
error. `--stdin-filepath` uses the same resolution without reading or writing
the named source file.

Formatting and syntax-only linting validate grammar with the Go 1.27 frontend;
they do not type-check source merely to diagnose version-gated semantics. For
example, a Go 1.25 module containing the Go 1.26 `new(expression)` form still
parses as an ordinary call-shaped expression and is formatted without claiming
that the program type-checks. Typed linting delegates the module language
version to `go/packages` and reports the resulting prerequisite error.

Rule metadata declares the earliest supported language family for each rule.
The scheduler omits a rule when the selected source version is older than that
minimum. The current built-in rules support Go 1.25 through Go 1.27.

Glippy v1.12.0 release archives are built with Go 1.27.4 for macOS and Linux on
amd64 and arm64. They do not require a separately installed Go runtime.
The module retains `go 1.27.0` as its minimum and recommends Go 1.27.4 through
`toolchain go1.27.4`. Current CI, corpus, fuzz, and release workflows pin Go
1.27.4. The Go command may choose a newer compatible toolchain according to the
user's toolchain policy; `GOTOOLCHAIN=local` disables automatic selection.
Windows and other operating systems are unsupported.

The [Go 1.27.4 formatting audit](../internal-docs/research/go-frontend-audit.md#go-1274-toolchain-refresh)
records upstream gofmt changes and their impact on Glippy's independent printer.
The patch refresh does not change the supported source-language range. The
corpus audit it records corrected formatter layouts that gofmt rewrote; the
[v1.1.0 formatter delta](releases/v1.1.0-formatter-delta.md) lists
each change.

Newer Go source is rejected until Glippy is rebuilt with a frontend that
understands it and the formatter, lint, corpus, and compatibility gates for
that language family pass. Adding a newer maximum does not automatically drop
the current minimum; supported-version changes are release compatibility
changes.

This source-language range is distinct from the lifetime of a published Glippy
binary. Which Glippy release receives fixes is defined by the
[product support policy](support-policy.md).
