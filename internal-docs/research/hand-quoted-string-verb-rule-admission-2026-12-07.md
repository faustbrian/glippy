# Hand-Quoted String Verb Rule Admission, 2026-12-07

## Candidate

Row B31 of the DEVELOP-6707 audit. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded the
Google style guide's "use %q" decision and left it out as low value with
one production hit. Low value is not a reason to reject, so DEVELOP-6714
admits `hand-quoted-string-verb` to the restriction preset.

## Existing Coverage

None. `printf-arguments` checks verbs against argument types, not quoting.

## Contract

The rule reads constant formats passed to functions whose output is a
message for people: `fmt.Errorf`, the `log` package's and `log.Logger`'s
`Printf`, `Fatalf` and `Panicf`, and the `testing` `Errorf`, `Fatalf`,
`Logf` and `Skipf` methods, without spread arguments. It reports a `%s`
without flags, width, precision or argument index that has the same quote
character, a double or a single quote, right before and right after it,
unless a backslash escapes the opening quote in the format's value, as in
a message that shows Go or JSON source, when the formatted value is a string or byte slice without a `Format`
method. For such a value `%q` prints the quoted text, escaping quotes and
control characters. The finding underlines the format and labels the value
as a related location.

`fmt.Sprintf`, `Printf`, `Fprintf` and `Appendf` are not read. The first
hit run included them, and their quoted `%s` built SQL literals, YAML
values, shell arguments, XML attributes and HTTP header parameters, where
Go's quoting would be wrong.

Positives with fixtures: double and single quotes, a raw-string format, a
byte slice, a defined string type, the `testing.T` and `testing.TB`
methods, a `log.Logger` method, the `log` functions, and a quoted `%s`
after another directive. Near misses with fixtures: quotes escaped with backslashes, `fmt.Sprintf`,
`fmt.Printf` and `fmt.Fprintf`, `log.Print`, mismatched quotes,
`%v`, a width, an argument index, a type with a `Format` method, a
`fmt.Stringer`, an unquoted `%s`, `%q`, a non-constant format, a missing
argument, spread arguments, an unparsable format, a local
printf wrapper, and a call through a function literal.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. A first run that also read `fmt.Sprintf`, `Printf`, `Fprintf`
and `Appendf` reported 14, 4 in applications A–D and 10 in golib, 10 of
them in tests. Eleven built text in another language: JSON documents, a
SQL literal, YAML and shell lines, an XML schema, an HTTP header parameter
and an HTTP signature base, where `%q` would produce the wrong quoting.
The other three are the three values of one status message built with
`Sprintf`, which is correct code. Those
functions are therefore not read. One golib module did not load because of
a type error in its tests.

## Presets

Hand quoting prints the same text for most values, so the rule is opt-in in
the restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits calls. It skips generated files, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. `%q` escapes characters the hand-quoted form prints as they are, and
it changes single quotes to double quotes, so the output differs.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
