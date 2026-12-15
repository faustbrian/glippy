# Bidirectional Control Character Rule Admission, 2026-12-07

## Defect

A Unicode bidirectional embedding, override, or isolate character reorders the
text around it when an editor, a terminal, or a review tool displays it. The
compiler reads the bytes in order, so the code a reviewer sees is not the code
that runs. The Trojan Source attack (CVE-2021-42574) puts the characters in a
comment so that an active check looks commented out:

```go
/*<RLO> } <LRI>if isAdmin<PDI> <LRI> begin admins only */
```

Here `<RLO>`, `<LRI>`, and `<PDI>` stand for U+202E, U+2066, and U+2069.
Displayed, the line reads as a comment followed by `if isAdmin {`; compiled,
the whole line is one comment. golangci-lint's bidichk and gosec G116 report
these characters anywhere in a file. This ports that check for DEVELOP-6749.

## Existing Coverage

`invisible-character-literal`, in the `style` preset, reports every Unicode
format character inside a string literal, the bidirectional controls among
them, and offers an escape fix. It does not look at comments or rune
literals, and no other Glippy rule does.

## Contract

The rule reads the file's token ledger and reports each occurrence of
U+202A to U+202E and U+2066 to U+2069, the nine characters bidichk reports by
default, in a comment or a rune literal. The range is the character itself,
and the message names the character and whether it sits in a comment or a
rune literal. A byte scan skips files that hold none of the characters
before the token ledger is copied.

## Split With `invisible-character-literal`

The two rules divide the file by token kind, so no character is reported
twice. `invisible-character-literal` keeps string literals, interpreted and
raw, because it already reports every invisible format character there and
has an escape fix. `bidirectional-control-character` takes comments and rune
literals, which nothing else checks. A fixture runs both rules over a file
with a control in a comment, a string literal, and a rune literal and expects
exactly one diagnostic for each.

Every built-in profile that enables `suspicious`, `strict` and `pedantic`,
also enables `style`, so those profiles report controls everywhere bidichk
does. A configuration that selects `suspicious` without `style` does not see
controls in string literals; the rule documents that limitation.

## Character Set

bidichk reports the nine embedding, override, and isolate controls. gosec
G116 also reports the left-to-right and right-to-left marks U+200E and U+200F,
and the ticket listed the Arabic letter mark U+061C too. The rule follows
bidichk and leaves the three marks out. A mark is an invisible strong
character: it can change where neutral characters such as punctuation are
displayed, but it cannot override a letter's own direction, so it cannot hide
code the way an override or an isolate can. Marks also appear in ordinary
right-to-left text in comments. A mark inside a string literal is still
reported by `invisible-character-literal`.

## Near Misses

These do not report, and each has a fixture: controls in interpreted and raw
string literals, which `invisible-character-literal` reports; the escape
sequences `\u202e` and `'\u2066'` written as text; Hebrew and Arabic letters
in a comment and a rune literal; the marks U+200E, U+200F, and U+061C; other
format characters such as U+200B, U+2060, and U+00AD; and the neighbouring
code points U+2029, U+202F, U+2065, and U+206A. An ordinary suppression is
honored.

## Preset

The rule joins the `suspicious` preset with the `suspicious` and `safety`
categories. A bidirectional control in source is either an attack or an
accident that makes a comment or a rune display out of order; there is no
need for the raw character, because a literal can spell it with an escape
sequence and a comment can name it. It is not in `correctness` because a
stray control in a comment does not change what the program does.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits each file once. It checks generated
files, as bidichk and gosec G116 do: a generator can copy a control character
from its input, and Glippy treats a file as generated when the marker
`// Code generated ... DO NOT EDIT.` appears anywhere in it, so skipping them
would let one marker comment hide the attack. Fixtures cover a marker in the
header and one at the end of the file. The rule supports Go 1.25 and later
and honors ordinary suppressions.

## Fix

No fix is offered. Deleting the character from a comment can break intended
right-to-left text, and a reviewer should see what the text was hiding before
it changes. In a rune literal, the help suggests the escape sequence.

## Frequency, Cost, And Dogfood

A read-only run of this rule and the extended `invalid-directive` over the
external application codebase's Go modules, without its two applications
under heavy rework, and every module under `golib`, 266 modules in all,
reported no bidirectional control character; a sample file with one confirmed
that the same command reports it. A text scan of the same trees for the nine characters
found none either. The focused benchmark is
`BenchmarkBidirectionalControlCharacterSyntax`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
