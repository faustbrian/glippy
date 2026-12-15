# Comment Sentence End Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the linters that a golangci-lint configuration runs
and Glippy lacks. This record covers godot v1.5.6 and admits
`comment-sentence-end` as a pedantic rule.

## Existing Coverage

`comment-missing-space` checks the space after `//`, and the exported-name
rules check that a doc comment exists. No rule checked how a comment ends.

## Contract

The rule follows godot's defaults: the `declarations` scope with the
period check on and the capital-letter check off. It checks the doc
comment of every top-level declaration and every comment group that
starts in the second column inside a top-level parenthesized `const`,
`var`, `type` or `import` block, and reports one whose last non-blank line
of text does not end with `.`, `?`, `!`, one of those followed by `)`, or
their full-width forms `。`, `？` and `！`.

As in godot:

- a comment without letters, such as a divider of dashes, is skipped;
- a cgo preamble containing `#include` or `#define`, and an example's
  `Output:` or `Unordered output:` block, are skipped;
- a last line that is indented by two spaces or a tab, as code examples
  are, that starts with a tag such as `nolint:` or `go:generate`, a
  hashtag such as `#nosec`, `//export` or `+build`, or that ends with a
  URL, counts as a valid end.

The finding underlines the text of the last line, and the safe fix
`add-period` appends a period after it, before a closing `*/`.

The doc of an `import "C"` declaration is a cgo preamble in any comment
style and is skipped. A last line that go/ast classifies as a directive,
such as `//line file.go:10` or `//extern puts`, counts as a valid end, so
the fix never appends a period to one. Comment text comes from the source
bytes, because go/scanner drops carriage returns from Comment.Text, so the
fix lands in the right place in files with CRLF line endings; fixtures
cover a `//`-style preamble, both directives and a CRLF block comment.

Positives with fixtures: a function, a constant whose doc comment has two
paragraphs, a one-line and a multi-line block comment, a comment in a
`const` block, and a last line with trailing spaces and non-ASCII
letters. Near misses with fixtures: comments that end with each valid
ending, comments inside a function and inline, an indented code example,
a final URL, `go:generate`, `nolint:` and `#nosec` lines, a divider, the
full-width endings, an undocumented declaration, a struct field comment,
an inline and an indented comment in a block, an `Output:` block and a cgo
preamble. godot's exclude patterns and capital-letter check are not
ported; a sentence that ends with a closing quotation mark is reported, as
in godot.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
74 findings, none of them in the applications and one in a test file. 71
are in one golib module whose option and worker doc comments are short
phrases such as "WithAddr setup the addr of redis", and 3 in another. All
are correct by the contract. One golib module did not load because of a
type error in its tests.

## Presets

The ticket places the rule in pedantic, and the evidence agrees: the rule
reports a documentation convention, not a defect, and a codebase either
follows it throughout or not at all.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits each file once. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

`add-period` inserts a period at the end of the last line of text. It is
safe: it changes only comment text.

## Compatibility

The rule is new in the pedantic preset, which only the pedantic profile
enables, so that profile reports more. This is a minor change.
