# Misspelled Word Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the linters that a golangci-lint configuration runs
and Glippy lacks. This record covers misspell, through golangci-lint's
fork `github.com/golangci/misspell` v0.8.0, and admits `misspelled-word`
as a pedantic rule.

## Existing Coverage

No rule checked spelling.

## Licence

misspell is MIT licensed, as Glippy is. The rule uses misspell's main word
list, `DictMain`, copied unchanged into
`internal/rules/misspell_dictionary.go` with a generated-file header
naming its source, and ports misspell's rules for skipping text that is
not words. `THIRD_PARTY_LICENSES.txt` lists the module and carries its
licence. No misspell code is linked; the word list adds no dependency.

## Contract

The rule splits each comment and each string literal, as written in the
source, into words of letters, digits and apostrophes, and reports a word
whose lower-case form is a misspelling in the list. Like misspell it:

- looks only at whole words, so a misspelling inside a longer word does
  not count;
- skips words in mixed case other than one leading capital, such as
  identifiers written in prose, and writes the correction in the word's
  case otherwise: lower case, upper case, or a leading capital;
- first blanks out URLs, e-mail addresses, file system paths, host names
  without capitals, and backslash escapes such as `\n`, keeping offsets.

Unlike misspell, the rule reads `\\` as one escape, so `"a\\other"` keeps
the word `other` instead of checking `ther`, and blanks a path that runs
to the end of a comment, which has no final newline for misspell's path
rule to stop at.

The rule also leaves alone text that tools read as data, which a safe fix
must not change: an example's output comment, detected as go/doc does by
matching `(?i)^\s*(unordered )?output:` against the group's text, so `//
output:` and `/* Output: */` count too, which `go test` compares with the
output; the doc of an `import "C"` declaration or spec, which cgo
compiles, in either comment style; comments that go/ast classifies as
directives, such as `//line`, `//extern`, `//export` and `//go:embed`;
import paths, where a respelling breaks the build; and struct tags, where
it would change a wire name. In comments, code spans in backquotes and
`[doc links]` name identifiers and are blanked out as well. go/scanner
drops carriage returns from comment text and raw strings, so the rule
reads both from the source bytes over each token's physical range, which
keeps offsets right in files with CRLF line endings. Fixtures cover each
of these, including a block comment and a raw string with CRLF endings.

golangci-lint's default mode runs misspell over the whole file as plain
text, identifiers included; its `restricted` mode checks only comments.
By default the rule checks comments and string literals. The boolean
option `identifiers`, off by default, adds identifiers for golangci-lint
parity: each occurrence is reported, with no fix, except a name selected
from an imported package, recognized by the import's name or its last path
element without a major version suffix, which cannot be renamed in this
code, because renaming an identifier is a refactoring its references in
other files must follow, and mixed-case names such as camelCase ones are
skipped, as misspell skips them. misspell's locale lists, extra words and
ignore rules are not ported.

Positives with fixtures: a capitalized and a lower-case word in a doc
comment, an upper-case word in a block comment, a word in an interpreted
and in a raw string, and a capitalized word after a host name with
capitals. Near misses with fixtures: correct words, mixed-case words,
words inside a URL, a path, a bracketed and a parenthesized path, a path
at the end of a comment, an e-mail address and a lower-case host name,
`\nto`, whose `nto` is in the list, an escaped backslash before a word,
and identifiers while the option is off. With the option on, fixtures
pin findings for an upper-case word in an underscored constant, a
function name and a variable, at declarations and uses, and skip a
camelCase parameter.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers first
reported 5 findings, all in string literals, 3 in the applications. Two
were false positives: `ther` in test strings such as
`"/provider\\other/acs"`, where misspell's escape rule blanked only `\o`.
The rule now reads `\\` as an escape, which removes both. The other three
are real misspellings in data: a status code from an external API, written
with `UNKOWN`, and a map key spelled `celcius`, which other code must
match exactly. They are why the string fix is a suggestion. One golib
module did not load because of a type error in its tests.

## Presets

The ticket places the rule in pedantic, and the evidence agrees: findings
are rare and correct, but a misspelling is not a defect, and in strings
it is often data that must stay as it is.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits each file once. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

`correct-spelling` replaces a word in a comment and is safe.
`correct-string-spelling` replaces a word in a string literal and is a
suggestion, because the string may be a key, a code or another value that
other code or systems match exactly.

## Compatibility

The rule is new in the pedantic preset, which only the pedantic profile
enables, so that profile reports more. This is a minor change.
