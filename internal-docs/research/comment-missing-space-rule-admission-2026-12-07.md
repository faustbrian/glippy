# Comment Missing Space Rule Admission, 2026-12-07

## Decision

Admit `comment-missing-space` to the opt-in `style` preset at warning
severity, with a safe fix. It ports gocritic's `commentFormatting`.

## Defect And Sources

Go comments put a space between `//` and the text; gofmt-formatted
standard library code and the doc comment guidelines follow that
convention. A comment such as `//this is a comment` reads like the
`//word:` directives that the toolchain and other tools reserve. gocritic
v0.15.0 (`commentFormatting_checker.go`) skips comment groups that start
with a block comment and comments of three bytes or fewer. It exempts the
prefixes `//go:generate `, `//line /`, `//nolint `, `//noinspection `,
`//region`, `//endregion`, `//<editor-fold`, `//</editor-fold>`,
`//export `, `///`, `//+`, `//#`, `//-` and `//!` without regard to case,
the exact text `//nolint`, and any comment matching `^//[\w-]+:.*$`. It
reports the first other comment of a group whose text starts with a rune
that is not a space, and its fix inserts a space after the slashes.

## Contract

The rule visits files on the syntax tier and applies gocritic's exemptions
and decision. It also leaves alone every comment that Glippy's source
classifier treats as a directive, which covers `//line ` with any
argument, `//nolint` followed by a tab and build constraints, and the
`//extern` (gccgo) and `//sys` and `//sysnb` (golang.org/x/sys code
generation) directives, which gocritic would report. It reports the first offending comment of each
comment group. The safe fix `insert-comment-space` inserts a space after
`//` in every offending comment of the group, so the fixed group passes
the rule.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers gocritic's
positive cases, a group with several offending lines and a spaced line
among them, a trailing comment, and the fixed source, which the rule then
accepts. Near misses are gocritic's negative cases: directives, `//nolint`
forms, `//noinspection`, divider lines, region markers, block comments,
a line comment right after a block comment in the same group, an empty
`//` and a tab-indented comment, plus `//nolint` with a tab, `//extern`,
`//sys`, `//sysnb` and a `//line` directive without a leading slash in
its file name.

## Divergence From gocritic

gocritic's fix inserts the space only in the reported comment; Glippy's
fix covers every offending comment of the group.

## False-Positive Boundary

Every report is a comment whose text starts right after the slashes and
that matches none of gocritic's directive exemptions. Prose written as
`//note: ...` is treated as a directive and not reported.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. The rule reported nothing.

## Preset

A formatting convention, so the opt-in `style` preset.

## Compatibility

A new rule in an opt-in preset. Default output does not change. It ships
in a minor release.

## Cost

One pass over the comments of each file.
