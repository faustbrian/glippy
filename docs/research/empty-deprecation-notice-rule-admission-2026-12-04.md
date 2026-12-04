# Empty Deprecation Notice Rule Admission, 2026-12-04

## Defect

A doc comment can mark an identifier deprecated without saying anything
else:

```go
// Open opens path.
//
// Deprecated:
func Open(path string) (*File, error)
```

go doc, gopls and Staticcheck read the paragraph that begins with
`Deprecated:` and show its text to every caller. Here the text is empty, so
each caller learns that it should move away but not where to or why. This is
the Go form of clippy's `deprecated_attributes_without_note`, recorded as
planned in the [clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler and `go vet` ignore comment content. Staticcheck SA1019 reports
uses of deprecated identifiers and shows the notice text, but never checks
that the text exists. The `exported-api-documentation` restriction rule
checks that doc comments exist and begin with the name, not their deprecation
paragraphs. No Glippy rule covers it.

## Contract

The rule reports a comment, at its source range, when a doc comment holds a
paragraph that is exactly `Deprecated:`:

- the doc comment belongs to the package clause, a declaration, a type or
  value specification, or a struct field or interface method;
- the `Deprecated:` line starts a paragraph, so it is the first line or
  follows a blank line; and
- nothing but spaces follows the colon, and the paragraph ends there, at a
  blank line, a directive line such as `//go:generate`, or the end of the
  comment.

Line comments and block comments are both read. A line comment keeps its
indentation after the first space, so a tab-indented `Deprecated:` inside a
code block is not a paragraph and is not reported.

## Near Misses

These do not report, and each has a fixture: a notice with text on the same
line, a notice whose text starts on the next line, `Deprecated:` in the
middle of a sentence or a paragraph, `Deprecated` without a colon, lowercase
`deprecated:`, a non-doc comment inside a function body, trailing line
comments on values and fields, a block comment with notice text, and an
indented code block line.

## False-Positive Boundary

A report is a deprecation paragraph with no text, which tooling displays as
an empty notice. A deliberate empty notice, for example while the
replacement is not yet public, needs a reasoned suppression. A notice whose
text starts on the following line is not reported. Staticcheck looks for
`Deprecated: ` with a space and text after it, so it may not recognize that
form at all; that is a separate defect left for a later contract.

## Preset

The defect is missing documentation rather than wrong behavior, so the rule
joins the opt-in `pedantic` preset with the style and maintainability
categories, as the catch-up queue planned. Clippy places the source lint in
restriction, but this check has no false-positive cost that would justify
enabling it only by exact rule ID.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits each file once, skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The replacement or the reason is a maintainer decision.

## Frequency, Cost, And Dogfood

The catch-up prototype found 0 empty notices among 300 `Deprecated:` lines
over the private application monorepo and the reusable `go-*` modules. A
read-only run of the implemented rule over all 149 modules under the
monorepo's applications and the reusable modules reported nothing. The rule
is preventive.

Each file costs one walk over its declarations plus one pass over each doc
comment's lines. The focused benchmark is
`BenchmarkEmptyDeprecationNoticeSyntax`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change.
