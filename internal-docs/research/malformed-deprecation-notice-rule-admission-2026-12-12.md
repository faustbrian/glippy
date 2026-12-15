# Malformed Deprecation Notice Rule Admission, 2026-12-12

## Defect

Go recognizes a deprecation only in a doc comment paragraph that begins
with `Deprecated: `. pkgsite then marks the identifier deprecated, and
Staticcheck SA1019 and gopls warn at every use. A notice that a person
can read but no tool recognizes warns no caller:

```go
// Open opens path.
//
// deprecated: use OpenFile.
func Open(path string) (*File, error)
```

The same holds for `DEPRECATED:`, `Deprecated,`, a misspelling such as
`Depreacted:`, a `Deprecated:` line inside another paragraph, and prose
such as "This function is deprecated" or "Deprecated! Use X".

gocritic reports these as `deprecatedComment`, one of its default checks,
which the external application codebase ran through golangci-lint before
it switched to Glippy. That switch documented the check as dropped. Part
of DEVELOP-6738.

## Existing Coverage

`empty-deprecation-notice` reports a `Deprecated:` paragraph with no
text. `deprecated-identifier-use` reports uses of identifiers that do
have a notice. Since 2026-12-12 `empty-deprecation-notice` also reports
a notice whose text starts on the line after `Deprecated:`, which tools
do not recognize. Nothing else reports a notice that is not recognized.

## Contract

The rule follows gocritic v0.15.0's `deprecatedComment` check line by
line. It inspects the doc comments that `empty-deprecation-notice`
inspects: the package clause, package-level declarations, type and value
specifications, struct fields and interface methods. Lines are normalized
as go/doc does: directives are dropped, one space after `//` is dropped,
and the common indentation is removed, so a line still indented belongs
to a code block. For each line of at least twelve characters it reports
the first that:

- begins with a case variant of `Deprecated: ` other than exactly that,
  or with `Deprecated, ` exactly, or in any case where the line starts a
  paragraph;
- begins, in any case, with one of gocritic's prose openings:
  `this type is deprecated`, `this function is deprecated`,
  `[[deprecated]]`, `note: deprecated`, `deprecated in`,
  `deprecated. use`, `deprecated! use` or `deprecated use`;
- begins, in any case, with one of gocritic's thirteen misspellings of
  `Deprecated: `, such as `Depreacted: ` or `Deprcated: `;
- begins with `Deprecated: ` but does not start a paragraph.

The finding is at the matched opening, and only the first match in a doc
comment is reported, as in gocritic.

Deliberate differences from gocritic:

- lines in code blocks are skipped, since they are example code;
- the wrapped lines of a recognized `Deprecated:` paragraph are skipped,
  since they are the notice's text, so a continuation line that begins
  "deprecated in v2" is not reported;
- directive lines such as `//go:noinline` are dropped before paragraphs
  are found, as go/doc drops them, so a notice after a blank line and a
  directive still starts a paragraph, while a notice after a directive
  in the middle of a paragraph does not;
- block comments are checked, which gocritic skips;
- the doc comments gocritic does not visit are checked too: the package
  clause and struct fields outside type declarations; import
  specifications, which gocritic visits, are not, since go/doc does not
  render their comments;
- the comma variant is matched in any case where it starts a paragraph,
  so gocritic's own example `deprecated, use FuncNew instead` is
  reported, and exactly elsewhere, as in gocritic, so a sentence wrapped
  onto a line that begins "deprecated, " is not.

## Near Misses

Each has a fixture: a recognized notice whose text also says "this
function is deprecated", an empty `Deprecated:`, "is deprecated:" at the
end of a line, "deprecated:" in the middle of a line, code block lines
indented with a tab and with spaces, `[[deprecated]]`, "this type is
deprecated" and "note: deprecated" in the middle of a line, a wrapped
sentence whose second line begins "deprecated. It", `Deprecated:use`
without a space, a line too short for a prefix, a local declaration, a
recognized notice in a block comment, a recognized notice whose wrapped
line begins "deprecated in", a sentence wrapped onto a line that begins
"deprecated, ", a notice after a blank line and a directive, a
suppressed notice and a generated file. A metadata test pins the preset,
tier, categories and the Go 1.25 minimum.

Positive fixtures cover each case and comma form, including gocritic's
exact `Deprecated, `, a notice after a directive in the middle of a
paragraph, a prose opening after a recognized notice's paragraph ends,
an opening split by a carriage return, each of the thirteen
misspellings in its own case and in lower case, each prose opening, a block comment, an indented
comment, a notice inside the first paragraph, and a CRLF block comment.

## False-Positive Boundary

A reported line opens like a deprecation notice that tools do not
recognize: a malformed prefix, a prose opening gocritic lists, or a
correct prefix that does not start a paragraph. Prose elsewhere in a line
is not reported. As in gocritic, a sentence wrapped so that a line begins
with one of the openings, such as "this type is deprecated" or
"deprecated in", is reported; that is rare in practice and reads as a
deprecation to anyone skimming the comment.

## Preset

The rule joins `suspicious`: a notice that tools do not recognize leaves
every caller unwarned.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only and reads only the file it reports on. It skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions. It shares the doc comment normalization of
`empty-deprecation-notice`, which this change moves into helpers both
rules use without changing that rule's behavior, except that a marker
with a stray carriage return inside is now reported instead of failing
the file's analysis.

## Fix

No fix is offered. The notice's wording is a maintainer decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the external
application codebase, apart from two applications under rework, reports 19
notices, all in Golib and all real: a `Deprecated:` line directly after
the summary line, with no blank line between, in go-postgres (8),
go-queue (5), go-queue-control-plane (2), go-rabbitmq-queues (2),
go-http-client (1) and go-math (1). None of those identifiers is shown as
deprecated by pkgsite or gopls. They are filed as DEVELOP-7359. The external
application codebase reports none.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.

## Tab After The Marker, 2026-12-13

A notice written as `Deprecated:` followed by a tab and its text is now
reported. go/ast's `CommentGroup.Text` drops the `//` and at most one
following space, strips only trailing white space from each line, and
leaves the rest of the line unchanged, so the tab survives into the
text. Staticcheck's deprecated facts
(`analysis/facts/deprecated/deprecated.go`) and gopls's
`astutil.Deprecation` (`internal/astutil/comment.go`) split that text
into paragraphs and test each with
`strings.HasPrefix(p, "Deprecated: ")`, so the tab form is never
recognized and callers are never warned. Before this change the rule
compared the first twelve characters with `Deprecated: ` and missed it.
Part of DEVELOP-7398.

The tab form is matched in any case, at the start of any line outside
code blocks and outside a recognized notice's paragraph. Where it starts
a paragraph it is reported with its own message: the notice separates
`Deprecated:` from its text with a tab, but pkgsite, gopls and
Staticcheck need a space. Inside a paragraph it is reported with the
message that `Deprecated: ` does not start a paragraph, since a space
alone would not make tools recognize it there. A marker followed by a
space and then a tab still starts with `Deprecated: `, which tools
recognize, so it is not reported. An exactly-cased `Deprecated:`
followed only by a tab is an empty notice, which
`empty-deprecation-notice` reports; a lower case `deprecated:` followed
only by a tab is reported by neither rule.

Positive fixtures cover a tab, a tab followed by a space, the lower
case form, the tab form inside the first paragraph, and the tab form
after a code block. Near misses cover the recognized `Deprecated: `
form, a space followed by a tab, the tab form in a code block, and a
marker followed only by a tab, in exact and in lower case.
