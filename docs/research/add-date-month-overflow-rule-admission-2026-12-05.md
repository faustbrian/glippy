# AddDate Month Overflow Rule Admission, 2026-12-05

## Defect

`time.Time.AddDate` adds years and months to the date fields and then
normalizes a day that does not exist. The
[time package documentation](https://pkg.go.dev/time#Time.AddDate) gives
the example: "AddDate(-1, 2, 3) applied to January 1, 2011 returns March 4,
2010", and notes that it normalizes "in the same way that Date does, so,
for example, adding one month to October 31 yields December 1". So 31
January plus one month is 3 March, or 2 March in a leap year. Billing
periods, renewals and month-based deadlines usually mean the last day of
the shorter month.

This is candidate 2 of DEVELOP-6614, which asked for an opt-in rule whose
finding asks for the intent, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

No Glippy rule, Staticcheck check or go vet analyzer reports `AddDate`.

## Contract

`add-date-month-overflow` reports a call of the `time.Time` method
`AddDate` whose years or months argument is not the constant zero. The
message names the normalization and asks whether it is meant; the help
says to keep `AddDate` where it is, or to clamp to the last day of the
target month.

## Near Misses

Not reported: `AddDate(0, 0, n)`, constant zero years and months in any
spelling, `AddDate` methods of other types, and `Add`. The fixtures in
`internal/rulecatalog/time_zones_test.go` pin each case.

## False-Positive Boundary

Every report is a call that can normalize. Calls on dates that can never
be past the 28th, such as the first of a month, cannot, and need a
reasoned suppression; the rule does not track day values.

## Preset

`restriction`, as the ticket asked: normalization is sometimes intended,
and the rule cannot tell which.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the method. It visits call expressions,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None: clamping and normalizing are both valid intents.

## Frequency, Cost, And Dogfood

A read-only run with `--only` over every Go module in the private
application monorepo at `ae64a43e27` (12 modules) and every module under the
local `go-*` checkouts (253 modules) reported 15 calls: 7 in production code and 8 in tests. Eight `go-*` modules did not load because their local checkouts reference
packages missing from sibling checkouts; that is checkout drift, not a rule
failure.

- 6 are in the monorepo's `rate` service, which sets retention deadlines
  with `AddDate(0, 24, 0)` and `AddDate(2, 0, 0)`. Normalization moves a
  deadline by a day at most, which a retention period tolerates, so the
  intent is normalization and each needs a reasoned suppression if the
  rule is enabled.
- 1 is `go-scheduler`'s cron compiler, which bounds its search with
  `AddDate(5, 0, 0)`; normalization is intended.
- The test reports build fixtures one month or year apart.

None is a defect. The rule is useful where month arithmetic sets billing
periods or renewals, which is why it is opt-in.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
