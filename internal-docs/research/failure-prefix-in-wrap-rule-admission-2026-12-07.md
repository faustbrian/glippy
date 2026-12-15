# Failure Prefix In Wrap Rule Admission, 2026-12-07

## Candidate

Row B27 of the DEVELOP-6707 audit. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded the
Uber and Google advice against "failed to", "unable to" and "couldn't" in
wrap text and found nothing to enforce, with zero hits. Zero hits are not a
reason to reject, so DEVELOP-6714 admits `failure-prefix-in-wrap` to the
restriction preset.

## Existing Coverage

None. `error-string-format` checks capitalization and trailing
punctuation only.

## Contract

The rule reads calls to the standard `fmt.Errorf` with a constant format
that wraps an error with `%w`, and reports the format when it starts,
ignoring letter case, with "failed to ", "unable to ", "couldn't " or
"could not ". Only the start is checked: that is where every wrapping level
adds the phrase, so the final message repeats it. `errors.New` text and
formats that print an error with `%v` start a chain rather than wrap one,
and are not reported.

Positives with fixtures: each phrase, an upper-case phrase, and a named
constant format. Near misses with fixtures: plain context, the phrase after
other context, `%v` instead of `%w`, words that only begin like the phrase,
a non-constant format, an unparsable format, and `errors.New`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings, as the survey found. One golib module did not load because of
a type error in its tests.

## Presets

The phrase is harmless where one level wraps, so the rule is opt-in in the
restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits calls. It skips generated files, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The replacement wording is the author's choice.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
