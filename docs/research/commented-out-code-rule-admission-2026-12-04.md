# Commented-Out Code Rule Admission, 2026-12-04

## Defect

Code kept in comments is dead:

```go
func run() {
	// legacyCleanup(ctx)
	cleanup(ctx)
}
```

The compiler never checks it, so it drifts from the code around it, and
readers cannot tell whether it is a reminder, an alternative, or an accident.
Version control already keeps old code. This is item 8 of DEVELOP-6496.

## Existing Coverage

No Go toolchain check, Staticcheck check, or Glippy rule looks at comment
contents for code. Glippy's comment-related rules, such as
`empty-deprecation-notice` and `exported-api-documentation`, inspect doc
comments for documentation problems only.

## Contract

The rule splits each comment group into runs at directive comments, such as
`//go:`, `//line`, `//export`, `//glippy:`, `//nolint`, `//lint:`, `#` cgo
lines, and build constraints, and inspects each run that starts its line. It
reports a run when its text, without comment markers and one leading space,
parses as a Go statement list or as Go declarations, and the statements do
something: an assignment or increment whose target has the shape of a
variable, field, element, or pointer, a call written without a space before
its parenthesis, a receive, a send, a declaration, a `go` or `defer`
statement, a `return` with values, or an `if`, `for`, `range`, `switch`, or
`select` statement, including a labeled loop. A statement whose comment line
holds only words and keywords, such as `return early` or `var x int`, is
treated as prose.

Doc comments of package-level declarations, the package comment, the cgo
preamble before `import "C"`, comments preceded by code on their line, and
example output blocks, matched case-insensitively as go/doc does, are never
inspected, because their contents are deliberate. Comments above local
declarations inside functions are inspected like any other comment.
Diagnostic ranges come from the physical source, so a CRLF block comment's
range ends at its `*/`.

## Near Misses

These do not report, and each has a fixture: a doc comment whose indented
example is real code, a cgo preamble holding Go-shaped lines, an example's
lowercase `// output:` block followed by code-shaped lines, `//line` and
`//export` directives that split a run, prose, a bare identifier such as `NOTE`, a bare
`return`, `TODO: retry(3)`, which parses as a labeled statement, `-1 means
unlimited`, an arithmetic note such as `37 * (10^256 - 1) = 37 * 10^256 -
37.`, which parses as an assignment to an expression, `return early`, `type
conversion needed`, `timeout (seconds)`, and `var shadowing intended`, and a
comment trailing code. The doc, cgo, and output fixtures each fail when their
exclusion is removed. Positive fixtures check that code after `//export` and
`//line` directives is still reported in its own run, that a commented-out
statement above a local declaration is reported, that a commented-out type
or constant followed by a function is reported, and, on CRLF input, that a
block comment's range ends at its physical `*/`.

## False-Positive Boundary

A report means the comment parses as Go that does something. Prose that
happens to have that shape, such as `f(x) releases` split across lines in a
way that parses, is still reported and needs rewording or a suppression.
Words-only lines, spaced parentheticals, and assignments to expressions are
treated as prose, which also hides short commented-out code such as
`// return err`. Because the rule is
pedantic and opt-in, that cost falls only on teams that select it.

## Preset

Commented-out code is a style and maintainability problem, so the rule joins
the opt-in `pedantic` preset, as the ticket asks.

## Tier, Generated Files, Versions, And Suppressions

It is a syntax-tier rule on whole files. It skips generated files, supports
Go 1.25 and later, and honors ordinary suppressions; a suppression directive
directly above a block splits it from the block, so the block's diagnostic
starts on the next line where the suppression applies.

## Fix

No fix is offered; the block may be a deliberate note that only needs
rewording.

## Frequency, Cost, And Dogfood

A read-only run over the ten applications under the monorepo's `apps` directory
and all 139 `golib` modules found two reports, both in `go-queue`'s
`benchmark_test.go`: a whole benchmark function kept in line comments, split
into two blocks by a blank line. It is dead code, not a defect, and was left in
place. An earlier version of the rule also reported an arithmetic note in
application A's money tests, `37 * (10^256 - 1) = 37 * 10^256 - 37.`, which
parses as an assignment to an expression; assignments now need a variable-shaped
target, and that note has a fixture.

Each comment run is parsed once as a statement list with `go/parser`,
without object resolution, and a second time as a file only when one of its
lines starts with `func` or `import`. The focused benchmark is `BenchmarkCommentedOutCodeFileAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset and changes no existing
rule.
