# Sprintf Concatenation Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the perfsprint v0.10.1 checks that a golangci-lint
configuration runs and Glippy lacks. This record covers perfsprint's
strconcat check, extended to formats such as `"%s%s"`, and admits
`sprintf-concatenation` as a restriction rule.

## Existing Coverage

`unnecessary-sprintf` reports a format that is exactly `%s` of a string.
No rule reported a format that joins strings with text.

## Contract

The rule reports `fmt.Sprintf` whose constant format consists of text and
plain `%s` or `%v` directives, one per argument, where every argument has
the predeclared type `string`, directly, through an alias, or as an
untyped string constant. `%%` counts as text. An explicit index is
accepted only when it names the next argument, as in `%[1]s`, so the
rewrite never reorders, repeats or drops an argument and keeps the order
in which they are evaluated.

fmt writes a string under `%s` and `%v` unchanged, so the concatenation
produces the same text and the same type. perfsprint accepts one
directive at the start or the end of the format; the rule accepts any
number, which the ticket asks for as `"%s%s"`. Concatenation computes the
total length and copies the parts into one allocation, where Sprintf
parses the format, boxes every argument into an interface, and formats
through a buffer.

Positives with fixtures: two adjacent directives, a prefix, a suffix,
`%[1]s`, an escaped `%%`, `%v` with an alias argument, a format built from
constants, a concatenated argument, and text with escapes. Near misses
with fixtures: exactly `%s`, a format without directives, `%d`, a width,
a flag, `%q`, a repeated or reordered explicit index, a defined string
type, a type with a `String` method, a byte slice, an error, too few or
too many arguments, a trailing `%`, a non-constant format, a spread
argument list, and `fmt.Sprint`.

## Frequency And Classification

The same capped run over 92 golib modules and eight application modules
reports 176 findings, 38 of them in the applications and 29 in test
files. Every inspected finding, one in eight spread over all modules, is
a correct rewrite. Most format error messages such as `"%s: %s"`, build
SQL from raw string templates, or name subtests: code that runs once per
error or per query, where the saved allocation does not matter, and
where `fmt.Sprintf` with a template often reads as well as the
concatenation.

## Presets

The ticket suggests performance. The findings are correct, but at 176 in
this corpus, mostly on cold paths and often no clearer as concatenation,
the rule is noisy enough that enabling it with the strict profile would
bury the other performance findings. It goes to the opt-in restriction
preset instead, where a project that wants the rewrite everywhere can
enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule visits call expressions with type information. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

`concatenate-strings` replaces the call with the concatenation, as a
suggestion. It writes the text as raw string literals when the format is a
single raw string literal and the text holds no backquote or carriage
return, which keeps multi-line SQL readable, and as interpreted string
literals otherwise. It wraps an argument that is itself a binary
expression in parentheses. Where the call is not a statement, an argument,
a composite literal element or a value that is assigned, sent or returned,
it wraps the whole sum in parentheses, so an index or slice such as `[:n]`
still applies to the whole string; there a sum of constants would itself
be a constant, which could become a duplicate switch case or map key or
make `len` a constant, so the fix is withheld when every argument is a
constant. It lets the fix engine remove a `fmt` import that is no longer
used, and it is withheld when it would remove comments.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
