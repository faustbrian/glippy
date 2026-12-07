# Block Padding Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the linters that a golangci-lint configuration runs
and Glippy lacks, and for whitespace either a small rule or a recorded
decision to rely on `glippy fmt`. This record admits `block-padding` as a
restriction rule.

## Decision: A Rule, Not Only `glippy fmt`

`glippy fmt` removes blank padding immediately inside braces
([formatter rules](../formatter-rules.md)), so code it formats never has
these lines. But `glippy fmt` is a different dialect from gofmt (ADR 0004),
and a codebase that keeps gofmt cannot adopt it just to drop golangci-lint's
whitespace check. A lint rule with a safe fix lets such a codebase keep
gofmt and still enforce the convention, and costs one syntax pass over the
blocks.

## Existing Coverage

Only `glippy fmt`, as above. No lint rule reported blank lines at block
edges.

## Contract

The rule follows whitespace v0.2.0 with its `multi-if` and `multi-func`
options off. For every block, including function bodies, function
literals, and the bodies of `switch` and `select` statements, it reports:

- a leading blank line: the first statement or comment starts more than
  one line below the opening brace;
- a trailing blank line: the last statement or comment ends more than one
  line above the closing brace.

As in whitespace, a comment on the opening brace's line moves the start to
the comment's end, a comment that starts there and continues below counts
as the first content, a comment on the closing brace's line does not count
as content, and an empty block is not reported. Blank lines at the edges
of case and select clauses, struct and interface types and composite
literals are not blocks and are not reported. whitespace checks only
blocks inside function declarations; the rule also checks function
literals at package level.

Positives with fixtures: leading and trailing lines in a function, several
leading lines in an `if`, a comment on the brace line, comments as first
and last content, a package-level function literal, a whitespace-only
line, a `switch` body, and a comment on the closing brace's line. Near
misses with fixtures: empty blocks with and without blank lines, tight
blocks, a blank line between statements, a one-line block, a multi-line
`if` condition, a comment that starts on the brace line and continues,
and a struct type.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the private application monorepo that the run covers reports
608 findings, 48 of them in the applications and 574 in test files; 557
are leading blank lines. 485 are in one golib module whose tests start
every function body with a blank line, and 45 in another. All are correct
by the contract. One golib module did not load because of a type error in
its tests.

## Presets

The findings are correct and the fix is safe, but the volume, concentrated
in codebases that follow the opposite habit consistently, makes the rule
noisy for a profile-wide preset. It goes to the opt-in restriction preset,
where a codebase that wants whitespace's check, typically one that keeps
gofmt, enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits blocks. It skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

`remove-blank-lines` deletes the blank lines. It is safe: it changes only
whitespace between tokens.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
