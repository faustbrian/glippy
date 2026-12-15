# Wrap Verb Position Rule Admission, 2026-12-07

## Candidate

Row B15 of the DEVELOP-6707 audit. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) recorded the
Google style guide's advice to put `%w` at the end of a format, or first
for a sentinel, and left it out as Google-only style with no production
hits. A style one source asks for and others do not oppose is a
restriction rule, so DEVELOP-6714 admits `wrap-verb-position`.

## Existing Coverage

None. `unwrapped-error-format` and `unwrapped-error-cause` check which verb
formats an error, not where `%w` sits.

## Contract

The rule reads calls to the standard `fmt.Errorf` with a constant format
and exactly one `%w` written without flags, width or argument index. It
reports the format when that `%w` is neither its first nor its last
directive text: something precedes it and something follows it. A format
with several `%w`, such as `"%w: %w"`, is left alone.

Positives with fixtures: a `%w` followed by more text, a trailing period
after `%w`, and a named constant format. Near misses with fixtures: a
sentinel first, `%w` last, `%w` alone, no `%w`, two `%w`, a `%w` with a
flag or an argument index, a non-constant format, an unparsable format, and
`errors.New`.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
52 findings, all in golib, 2 in tests. Nearly all put a sentinel after a
context prefix and a detail after it, as in
`fmt.Errorf("file resolver: %w: no allowed roots", ErrResourceDenied)`;
three put a cause before a subprocess's output. All match the contract;
none is a defect, since `errors.Is` still finds the wrapped error. One
golib module did not load because of a type error in its tests.

## Presets

Only the Google guide states the placement, so the rule is opt-in in the
restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits calls. It skips generated files, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Moving the verb changes the error's text.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
