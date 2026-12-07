# Parse Without Location Rule Admission, 2026-12-05

## Defect

`time.Parse` reads a value without a zone or offset as UTC. The
[time package documentation](https://pkg.go.dev/time#Parse) says: "In the
absence of a time zone indicator, Parse returns a time in UTC." A pickup
date, billing period or carrier timestamp written in the business's local
time is then off by the zone offset, and near midnight it lands on the
wrong day:

```go
day, _ := time.Parse("2006-01-02", "2026-03-01") // midnight UTC, 02:00 in Helsinki
```

`time.ParseInLocation` takes the intended location.

This is candidate 3 of DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

`invalid-time-parse-layout` and `time-layout` check that a layout is
valid, not which location it is read in. No Staticcheck check or go vet
analyzer reports it.

## Contract

`parse-without-location` reports a direct `time.Parse` call whose layout
is a constant with a date element (year, month number or name, weekday,
day of month or day of year) and no zone element (`MST`, the `Z07` forms or
the `-07` forms), unless the layout ends in a literal `Z`, `UTC` or `GMT`,
which states that the input is UTC, or the call's time result is assigned
to the blank identifier, which only validates the input.

The `packages` option lists the import paths of packages that handle
business-local times; a trailing `/...` selects a package and everything
below it, and an external test package counts as the package it tests.
When the list is empty the rule checks every package where it is enabled.
An entry that is empty, relative, starts or ends with a slash, or has
`...` anywhere but a trailing `/...` fails the analysis when the rule
runs, with a message naming the entry. Teams can also scope it with `[[lint.overrides]]` paths.

## Near Misses

Not reported: layouts with a zone (`time.RFC3339`, `MST`, `-0700`,
`Z07:00`), layouts ending in a literal `Z`, `UTC` or `GMT`, validation
calls such as `_, err := time.Parse(layout, value)`, time-only layouts
such as `15:04`, non-constant layouts,
`time.ParseInLocation`, other `time` functions, and packages outside a
non-empty `packages` list. The fixtures in
`internal/rulecatalog/time_zones_test.go` pin each case, including a
package-scoping test with an exact path and a `/...` tree.

## False-Positive Boundary

Inputs that are UTC by contract, such as a provider's documented UTC
timestamps without a zone, are correct with `time.Parse`. The rule cannot
know the contract, so the configuration decides: list only packages that
handle local business times, and in them write
`time.ParseInLocation(layout, value, time.UTC)`, which states the contract,
or add a reasoned suppression.

## Preset

`restriction`. Whether a zoneless input is local or UTC depends on the
data contract, so the rule is opt-in and is meant to be scoped with the
`packages` option.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `time.Parse` and the constant layout. It
visits call expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: the location to use is a business decision.

## Frequency, Cost, And Dogfood

A read-only run with `--only` and an empty `packages` list, so every
package counts as business-local, over every Go module in the private
application monorepo at `ae64a43e27` (12 modules) and every module under the
local `go-*` checkouts (253 modules) reported 43 calls, all in
production code. Eight `go-*` modules did not load because their local checkouts reference
packages missing from sibling checkouts; that is checkout drift, not a rule
failure.

- 21 are in the monorepo's application A carrier adapters and 12 in application
  B catalogue imports, most parsing `time.DateOnly` business dates such as
  collection dates and catalogue validity ranges. Where the date is only
  compared with other dates parsed the same way, UTC midnight is consistent and
  the result is correct; where it meets an instant, the day boundary is off by
  the Helsinki offset. One carrier's pickup windows are parsed with
  `2006-01-02T15:04:05`, which reads the carrier's local wall-clock times as
  UTC; that is an unconfirmed suspicion that needs the carrier's contract to
  settle.
- 5 are in `go-*` modules: expiry and review dates in `go-analysis` and
  `go-library-tools` configuration, and date inputs in `go-opening-hours`
  and `go-prompts`. They are calendar dates whose zone is part of the
  library's contract.
- The remaining monorepo reports, in applications C, D and E, parse dates the
  same way.

The run also showed why two forms are exempt. Before the exemptions it
reported 12 more calls in `go-identity` and `go-kafka` whose layout ends in
a literal `Z`, which states UTC, and 16 calls whose time result is
discarded because they only validate the input format.

A run over Glippy itself reports 4 calls of the same calendar-date kind:
suppression, baseline and configuration expiry dates.

None is a confirmed defect. The counts show why the rule must be scoped:
with `packages` listing only the packages that handle local business times,
the reports are the calls worth checking.

The rule resolves the callee of each call and scans a constant layout
once.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
