# Duplicate Word Rule Admission, 2026-12-12

## Defect

A word written twice in a row, such as "the the", is almost always a
slip made while editing a sentence. In a doc comment it shows up in go
doc, and in a message it reaches users. This is golangci-lint's dupword,
one of the checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at repeated words.
`misspelled-word` reports misspellings in the same comments and string
literals, but not repeats.

## Contract

`duplicate-word` reports a word of letters immediately repeated, at the
second occurrence. In a comment the two words may be on consecutive
lines of a block comment; in a string literal they must be on the same
line, because a multi-line string is usually SQL, Lua or shell text in
which a keyword ends one line and starts the next. Both words must stand
alone between whitespace, the second optionally followed by punctuation,
so `findings=%d`, `read:user`, escape sequences such as `\xff\xff` and
text that the redaction blanks out never pair. It reuses
`misspelled-word`'s skipping of example output, cgo preambles,
directives, import paths, struct tags, URLs, file paths, code spans and
doc links. A comment finding carries a safe fix that removes the repeat.

Differences from dupword: words are compared case-sensitively as dupword
does, but dupword's `keywords` and `ignore` options have no counterpart,
and a repeat across two `//` comment lines is not seen, since each line
is checked alone.

## Near Misses

Fixtures cover words that differ in case, a repeat across a blank line
in a block comment, a repeat across lines of a raw string, a repeat in
a struct tag, a URL, a code span, a directive and an example's output,
fields joined to other text such as `findings=1` and `read:user`, and
words split by an escape sequence, a slash or a dotted name. A third
repeat is reported once.

## False-Positive And False-Negative Boundaries

A reported word is repeated, but the repeat may be on purpose: test
data such as BIP-39 vectors (`abandon abandon`), formatted type lists
(`[string string]`), SQL (`REPEATABLE READ READ ONLY`, `ARRAY ARRAY`),
Lua (`end end`) or prose about a value (`page after after`, `and or
or`). Repeats across two `//` lines or in a different case are missed.

## Preset, Tier And Fix

The rule joins `restriction`, rather than `pedantic` where
`misspelled-word` sits, because most repeats in the corpus are
deliberate. It is syntax-only, reads each file once, supports Go 1.25
and later, and honors ordinary suppressions. The comment fix is safe; a
string literal gets no fix, because the string may be data that other
code matches.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 50 repeats, 9 in the private
monorepo and 45 in test files, almost all deliberate test data. The
only clear defect is a carrier status text in the private monorepo that
repeats "the". Before the same-line and whitespace-gap limits the run
reported 272, mostly SQL `AND` keywords split by a line break or a
dotted column name.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
