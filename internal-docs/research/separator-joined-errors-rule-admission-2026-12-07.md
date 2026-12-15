# Separator Joined Errors Rule Admission, 2026-12-07

## Candidate

Row B36 of the DEVELOP-6707 audit. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded
go-skills' advice to use `errors.Join` rather than `fmt.Errorf("%w; %w")`
and found nothing to enforce: no format joined errors with a separator
alone, and the calls with several `%w` put a sentinel first, as in
`"%w: %w"`. Zero hits are not a reason to reject, so DEVELOP-6714 admits
`separator-joined-errors` to the restriction preset, with the sentinel form
left out.

## Existing Coverage

None. `unwrapped-error-cause` suggests `"%w: %w"` for a sentinel and a
cause, which this rule does not report.

## Contract

The rule reads calls to the standard `fmt.Errorf` whose constant format is
two or more `%w` directives without flags, width or argument index, the
first at the format's start and the last at its end, separated each time
by the same non-empty text made only of spaces, tabs, newlines, semicolons,
commas and vertical bars. A colon makes the first error a classifier, so
`"%w: %w"` is not reported.

Positives with fixtures: `"%w; %w"`, `"%w\n%w"`, three errors joined by
commas, and a named constant format. Near misses with fixtures: a sentinel
first, parentheses, a `%v`, mixed separators, leading context, a trailing
period, no separator, one `%w`, argument indexes, a `%%` in the separator,
a word separator, a non-constant format, an unparsable format, and
`errors.Join` itself.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings, as the survey found. One golib module did not load because of
a type error in its tests.

## Presets

Joining with a separator is valid Go and keeps both errors in the chain, so
the rule is opt-in in the restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits calls. It skips generated files, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. `errors.Join` separates the messages with newlines and drops nil
errors, where `fmt.Errorf` prints `%!w(<nil>)`, so the text and the nil
handling change.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
