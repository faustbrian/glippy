# Month As Minutes Layout Rule Admission, 2026-12-06

## Defect

In a Go time layout, `01` is the month and `04` is the minutes. A layout
copied from a strftime or PHP pattern, where `m` or `%M` means minutes,
often comes out as `"15:01:05"`: it formats the month in the minutes'
place, so a time of 14:30 in December prints as `14:12`, and it parses a
minute value as a month. This is part of DEVELOP-6710 under DEVELOP-6707.

## Sources

The `time` package documentation of the layout tokens: "01" is the
zero-padded month and "04" the zero-padded minute, with "15", "03" and
"3" for the hour.

## Existing Coverage

`time-layout`, the standard `timeformat` analyzer, reports only the
transposed date `2006-02-01`. `invalid-constant-arguments` reports a
`time.Parse` layout that cannot parse itself, which `"15:01"` can. The
opt-in `date-format-in-server-zone` catches such a layout only by chance,
and only for `Format` in configured packages.

## Contract

The rule reports a constant layout, a literal or a named constant, passed
to `Time.Format`, `Time.AppendFormat`, `time.Parse` or
`time.ParseInLocation`, in which an hour token, `15`, `03` or `3`, with no
digit right before it, is followed by `:01`. It reports in test files
too, where a wrong layout is just as wrong.

## Near Misses

Each has a fixture: `"15:04:05"`, a date-only layout, a layout with the
day before the hour, `"13:01"`, which Go reads as month 1, hour 3 and
month 01, a layout in a variable that is not constant, a `"15:01"` string
passed to another function, a `time.Duration` method, `time.Now`, and a
method expression call `time.Time.Format(at, "15:01")`, whose layout is
the second argument.

Positives: `"15:01:05"` as a literal and as a named constant, `"3:01 PM"`,
`"2006-01-02 03:01"` in `AppendFormat`, `"2006-01-02T15:01"` in
`time.Parse`, and `"15:01"` in `time.ParseInLocation`.

## False-Positive Boundary

A layout that means the month after an hour on purpose, such as an
hour-and-month code, is reported; no such layout appeared in the hit run.
A layout built at run time, or a method expression call, is not checked.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib
at any depth, 268 modules including Glippy, reported one site:
`request.ReadyAt.Format("15:01:05")` in
`mono/apps/ship/internal/ship/provider/bring/pickup.go`, the Bring pickup
ready time. It is a real defect, already filed as DEVELOP-6641: Bring
receives the month as the minutes of the ready time.

## Preset

Every report formats or parses the month where the minutes belong, which
is a real defect on ordinary input; the one hit run site is one. The rule
joins the `suspicious` preset, which the `strict` and `pedantic` profiles
enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the `time` functions and constant
layouts. It skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The layout may be wrong in other places too; replace the `01` after
the hour with `04`.
