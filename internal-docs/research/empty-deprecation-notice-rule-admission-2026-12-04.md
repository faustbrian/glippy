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

A paragraph that begins with `Deprecated:` is Go's deprecation notice.
pkgsite shows its text, and Staticcheck SA1019 and gopls report uses of the
identifier with it. Both of those look for `Deprecated: ` followed by text,
so a bare notice is not recognized at all: callers are never warned, and
pkgsite marks the identifier deprecated with no explanation. `go doc` shows
the paragraph as plain text. This is
the Go form of clippy's `deprecated_attributes_without_note`, recorded as
planned in the [clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler and `go vet` ignore comment content. Staticcheck SA1019 reports
uses of deprecated identifiers but silently ignores a notice without text. The `exported-api-documentation` restriction rule
checks that doc comments exist and begin with the name, not their deprecation
paragraphs. No Glippy rule covers it.

## Contract

The rule reports the `Deprecated:` text, at its physical source range, when a
doc comment holds a paragraph that is exactly `Deprecated:`:

- the doc comment belongs to the package clause, a package-level
  declaration, a type or value specification, or a struct field or interface
  method; local declarations in function bodies are not inspected;
- the `Deprecated:` line starts a paragraph, so it is the first line or
  follows a blank line; and
- nothing but spaces or tabs follows the colon. When the paragraph ends
  there, at a blank line or the end of the comment, the notice is empty;
  when it continues on the next line, the notice has text that
  Staticcheck and gopls do not see.

Line comments and block comments are both read, following the
go/doc/comment rules. Directive lines, by the go/ast rule such as
`//go:generate` or `//export cb`, are removed first, so they neither break
nor extend a paragraph. The indentation shared by every non-blank line is
then stripped, and a line that is still indented belongs to a code block, so
an indented `Deprecated:` is not a paragraph. The range is located in the
physical source, because the parser drops carriage returns from block
comment text.

## Near Misses

These do not report, and each has a fixture: a notice with text on the
same line, including one that wraps onto the next line, `Deprecated:` in
the middle of a sentence or a paragraph, `Deprecated` without a colon,
lowercase `deprecated:`, a non-doc comment inside a function body,
trailing line comments on values and fields, a block comment with notice
text, indented code block lines in line and block comments, and local
declarations in function bodies and function literals. Positive fixtures
cover the package clause, functions, types, struct fields, interface
methods, grouped constants, block comments, a notice before
`//go:generate` or `//export`, `//Deprecated:` without a space, a block
comment in a file with CRLF line endings, and notices whose text starts
on the next line, including after a trailing space or tab, after a
dropped directive, and in a line such as `//https://example.com/v2` that
looks like a directive but is not one.

## False-Positive Boundary

A report is a deprecation paragraph with no text, which pkgsite displays
as an empty notice and Staticcheck and gopls ignore, or, since
2026-12-12, a notice whose text starts on the line after `Deprecated:`.
A deliberate empty notice, for example while the replacement is not yet
public, needs a reasoned suppression.

## Preset

The defect is missing documentation rather than wrong behavior, so the rule
joins the opt-in `pedantic` preset with the style and maintainability
categories, as the catch-up queue planned. Clippy places the source lint in
restriction, but this check has no false-positive cost that would justify
enabling it only by exact rule ID.

A notice whose text starts on the next line is a recognition failure,
the contract of `malformed-deprecation-notice` in `suspicious`. It stays
in this rule because DEVELOP-6723 closes this rule's own recorded
limitation; moving the case to `malformed-deprecation-notice` and
`suspicious` is a separate preset decision.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits each file once, skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The replacement or the reason is a maintainer decision.

## Frequency, Cost, And Dogfood

The catch-up prototype found 0 empty notices among 300 `Deprecated:` lines
over the external application codebase and the reusable `go-*` modules. A
read-only run of the implemented rule over all 149 modules under the
codebase's applications and the reusable modules reported nothing. The rule
is preventive.

Each file costs one walk over its declarations plus one pass over each doc
comment's lines. The focused benchmark is
`BenchmarkEmptyDeprecationNoticeSyntax`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change.

The 2026-12-12 widening to notices whose text starts on the next line is
a material change to this opt-in rule's reporting boundary, so under
`compatibility-policy.md` it ships in a minor release, not a patch.

## Text On The Next Line, 2026-12-12

DEVELOP-6723 closed the limitation that a notice whose text starts on the
following line was not reported. Staticcheck's deprecated facts and the
gopls `astutil.Deprecation` helper both split `doc.Text()` into
paragraphs and accept only a paragraph that starts with `Deprecated: `,
a space included. `doc.Text()` trims trailing space from each line, so a
paragraph whose first line is `Deprecated:` and whose text continues on
the next line is never recognized, and callers are not warned. The rule
reports it under the message key `deprecation-text-on-next-line`.

Lines are now read as `go/ast` reads them, with one space after `//`
dropped, so a URL or other text written right after `//` on the next line
counts as notice text rather than making the marker line look indented.
Fixtures move the three former near misses with text on the next line,
one after a dropped directive, to positives and add a block comment with
trailing space after the marker; a notice with text on the marker line
that wraps onto the next line stays clean.

A read-only run over the Golib modules and the private application
modules reports the same 19 findings for this rule and
`malformed-deprecation-notice` before and after the change; no notice in
that code puts its text on the next line.
