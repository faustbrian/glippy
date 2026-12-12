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

The same holds for `DEPRECATED:`, `Deprecated.`, `Deprecated,`, a
misspelling such as `Depreacted:`, and prose such as "This function is
deprecated" or "deprecated, use X instead".

gocritic reports these as `deprecatedComment`, one of its default checks,
which the private application monorepo ran through golangci-lint before
it switched to Glippy. That switch documented the check as dropped. Part
of DEVELOP-6738.

## Existing Coverage

`empty-deprecation-notice` reports a `Deprecated:` paragraph with no text.
`deprecated-identifier-use` reports uses of identifiers that do have a
notice. Nothing reports a notice that is not recognized.

## Contract

The rule inspects the doc comments that `empty-deprecation-notice`
inspects: the package clause, package-level declarations, type and value
specifications, struct fields and interface methods. A doc comment with a
paragraph that begins with `Deprecated: ` is skipped. In any other, it
reports the first line outside a code block that:

- begins with `Deprecated: `, `Deprecated. ` or `Deprecated, ` in any
  case other than exactly `Deprecated: `, or with one of gocritic's eleven
  one-letter misspellings of `Deprecated: `; or
- contains one of gocritic's prose patterns, case-insensitively:
  `this function is deprecated` or `this type is deprecated`,
  `deprecated use X instead` with an optional `.` or `!` after
  `deprecated`, `[[deprecated]]`, or `note: deprecated`.

Lines are normalized as go/doc does: directives are dropped, the common
indentation is removed and one space after `//` is ignored, so a line
still indented belongs to a code block. The finding is at the prefix or
the matched prose.

Deliberate differences from gocritic: a doc comment that already has a
`Deprecated:` paragraph is not checked further, since a tool already
recognizes it, and block comments are checked, which gocritic skips.

## Near Misses

Each has a fixture: a recognized notice whose text also says "this
function is deprecated", an empty `Deprecated:`, "is deprecated:" in
prose, "deprecated:" in the middle of a line, a code block line, prose
with "deprecated, use X" but no "instead", `Deprecated:use` without a
space, a correctly spelled notice inside the first paragraph, a line too
short for a prefix, a local declaration, and a recognized notice in a
block comment.

Positive fixtures cover each prefix form on a package clause, functions, a
type, a struct field, an interface method, a constant, a block comment
with prose, `[[deprecated]]`, an indented comment and a CRLF block
comment.

## False-Positive Boundary

A reported comment has no paragraph that tools recognize as a notice, and
either begins a line as a malformed notice or says in gocritic's phrasing
that the identifier is deprecated. Either way callers are not warned.

## Preset

The rule joins `suspicious`: a notice that tools do not recognize leaves
every caller unwarned.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only and reads only the file it reports on. It skips
generated files, supports Go 1.25 and later, and honors ordinary
suppressions. It shares the doc comment normalization of
`empty-deprecation-notice`, which this change moves into helpers both
rules use without changing that rule's behavior.

## Fix

No fix is offered. The notice's wording is a maintainer decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the private
application monorepo, apart from two applications under rework, reports
nothing. The rule guards the convention those modules already follow.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
