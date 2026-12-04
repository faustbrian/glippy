# Invisible Character Literal Rule Admission, 2026-12-04

## Convention

A zero-width space, a bidirectional override, or a raw control character
inside a string literal is invisible or misleading in an editor and in
review, so the string is not what it looks like.

Staticcheck reports this as ST1018. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule inspects string literal contents for invisible characters.

## Contract

The rule reports a string literal containing a Unicode format character
other than the tag characters, variation selectors, zero-width joiners in
emoji sequences, and the visible Arabic format characters Staticcheck
allows, or a control character other than tab, newline, and carriage
return.

## Near Misses

These do not report, and each has a fixture, most of them from Staticcheck's
tests:
tabs and newlines, escape sequences such as `\u200b`, emoji family, flag, and
subdivision-flag sequences, a visible Arabic format character, and a rune
literal holding a raw U+200B.

## Parity With Staticcheck

On Staticcheck's ST1018 fixture the rule reports exactly Staticcheck's
positives.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits basic literals. It skips generated files, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

The safe fix `escape-invisible-character` replaces each character with
its escape sequence, which keeps the string's value. Staticcheck also offers
deleting the characters; Glippy allows one fix per safety class. A raw
string literal gets no fix, because escape sequences have no meaning inside
backquotes.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local dependencies are out of
step (`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the
three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkStaticcheckStyleRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
