# Month As Minutes Layout Rule Admission, 2026-12-06

## Defect

In a Go time layout, `01` is the month and `04` is the minutes. A layout
copied from a pattern such as `HH:mm:ss` in Java, ICU, .NET or moment,
where `mm` means minutes, often comes out as `"15:01:05"`: it formats the month in the minutes'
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

The rule reports a constant layout, a literal, a named constant or a
constant expression, passed to `Time.Format`, `Time.AppendFormat`,
`time.Parse` or `time.ParseInLocation`, also through a method expression
such as `time.Time.Format(at, layout)` or `(*time.Time).Format(&at,
layout)`, in which an hour token, `15`, `03` or `3`, is followed by the
zero-padded month `01` directly or after one `:`, `.` or `h`. The layout
is read with the tokenization of the `time` package's layout parser, so
`"200615:01"` is the year, the hour and the month, and `"13:01"` is month
1, hour 3 and month 01. Other separators are not taken as a time
separator, because an hour followed by a space, `/` or `-` and then `01`
may start a date, as in `"15 01/02/2006"`. It reports in test files too,
where a wrong layout is just as wrong.

## Near Misses

Each has a fixture: `"15:04:05"`, a date-only layout, a layout with the
day before the hour, an hour followed by a date after a space or a `-`,
fractional seconds, the underscore, numbered, zone and name tokens, a
layout in a variable that is not constant, a `"15:01"` string passed to
another function, a `time.Duration` method, `time.Now`, a two-value
argument to `AppendFormat`, and calls through a method value and a
function value.

Positives: `"15:01:05"` as a literal and as a named constant, `"3:01 PM"`,
`"2006-01-02 03:01"` in `AppendFormat`, `"2006-01-02T15:01"` in
`time.Parse`, `"15:01"` in `time.ParseInLocation`, `"13:01"`, `"15.01"`,
`"15h01"`, `"150105"`, `"200615:01"`, a method of an embedded `time.Time`,
the constant expression `"15" + ":01"`, and the method expressions
`time.Time.Format` and `(*time.Time).Format`.

## False-Positive Boundary

A layout that means the month after an hour on purpose, such as an
hour-and-month code, is reported; no such layout appeared in the hit run.
A layout built at run time, or a call through a method value or a
function value, is not checked.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib
at any depth, 268 modules including Glippy, reported one site:
`request.ReadyAt.Format("15:01:05")` in
`mono/apps/ship/internal/ship/provider/bring/pickup.go`, the Bring pickup
ready time. It is a real defect, already filed as DEVELOP-6641: Bring
receives the month as the minutes of the ready time. The run was repeated
after the rule moved from a pattern match to the layout tokenization and
the `.`, `h` and adjacent forms, and found the same single site.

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
