# Date Format In Server Zone Rule Admission, 2026-12-05

## Defect

`Format` and `AppendFormat` write a `time.Time` in its own location. A
value from `time.Now`, or one read without a location, is in `time.Local`,
which is UTC in our containers. A billing period, pickup date or invoice
date for a Finnish customer then falls on the previous day between
midnight and 02:00 or 03:00 Helsinki time:

```go
period := time.Now().Format("2006-01") // previous month at 00:30 on the 1st in Helsinki
```

The [time package documentation](https://pkg.go.dev/time#Time.Format)
defines Format in terms of the time's own location; `In` converts it.

This is the formatting counterpart of `parse-without-location`, added in a
comment on DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

No Glippy rule, Staticcheck check or go vet analyzer reports which zone a
date is formatted in.

## Contract

`date-format-in-server-zone` reports `t.Format(layout)` and
`t.AppendFormat(b, layout)` on a `time.Time` when the layout is a constant
with a date element and no zone element, unless `t` has a location the
code chose:

- a call to `In` or `UTC`;
- `time.Parse`, whose result keeps the input's own zone or UTC, so a
  round trip such as `parsed.Format(time.DateOnly) == value` writes back
  the date that was read;
- `time.ParseInLocation`, or `time.Date` with a location other than
  `time.Local`;
- `Add`, `AddDate`, `Truncate` or `Round` on such a value; or
- a local variable that every assignment in the file gives such a value,
  where an update from itself, as in `local = local.Add(d)`, keeps the
  location. Parameters and named results always count as unconverted,
  because the caller or the return statement supplies them.

A layout ending in a literal `Z` is reported too: the `Z` claims UTC, so
formatting a time that is not in UTC with it is wrong as well.

`Local()` counts as the server zone and is reported. The `packages` option
scopes the rule as it does `parse-without-location`.

## Near Misses

Not reported: converted values and variables as above, layouts with a zone,
time-only layouts, non-constant layouts, `String`, and packages outside a
non-empty `packages` list. Reported: `time.Now()`, parameters, fields,
`Local()`, `time.Date(..., time.Local)`, a variable with one unconverted
assignment, a multi-value result other than `ParseInLocation`'s, and range
variables. The fixtures in `internal/rulecatalog/time_zones_test.go` pin
each case.

## False-Positive Boundary

A helper that formats a time its caller already converted is reported,
because parameters are not followed across calls. Converting inside the
helper, on the receiver or into a new local, fixes the report and the
risk; reassigning the parameter does not, because the parameter also holds
the caller's value. Values converted with `UTC`
count as converted, because the conversion states the zone.

## Preset

`restriction`. Whether a date is business-local depends on the package, so
the rule is opt-in and is meant to be scoped with the `packages` option.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits call expressions, indexes the file's local
assignments once, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: the location to convert to is a business decision.

## Frequency, Cost, And Dogfood

A read-only run with `--only` and an empty `packages` list, so every
package counts as business-local, over every Go module in the private
application monorepo at `ae64a43e27` (12 modules) and every module under
the local `go-*` checkouts (253 modules) reported 102 calls: 78 in
production code and 24 in tests. Eight `go-*` modules did not load because their local checkouts reference
packages missing from sibling checkouts; that is checkout drift, not a rule
failure.

- 34 are in the monorepo's application A carrier adapters, which format
  `time.Now()` or a request time with `time.DateOnly` or `02.01.2006` as a
  shipping, pickup or manifest date. In UTC containers the date is the previous
  day between midnight and 02:00 or 03:00 Helsinki time. These are unconfirmed
  suspicions: whether the carrier expects the Finnish date depends on each API
  contract.
- 15 are in application B templates that print shipment, invoice and receipt
  dates, 10 in application C delivery presentation, and the rest in applications
  D, E and F and `go-config`, where the time comes from a parameter or field the
  rule does not follow.
- 8 are in `go-identity`'s session store, which formats stored times with
  a layout ending in a literal `Z`. They are correct when every caller
  passes a UTC time, which the rule cannot see across the call.
- One report in application A's pickup adapter for a carrier is a confirmed
  defect of a different kind: `request.ReadyAt.Format("15:01:05")` uses `01`,
  the month, where `04`, the minute, was meant. The rule reports it because the
  layout has a date element.

Before `time.Parse` results counted as having a chosen location, 14 more
reports were round-trip validators such as
`parsed.Format(time.DateOnly) == value`; they are exempt now.

The focused benchmark is `BenchmarkDateFormatInServerZonePackageAnalysis`.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
