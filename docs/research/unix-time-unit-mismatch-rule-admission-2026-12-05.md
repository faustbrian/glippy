# Unix Time Unit Mismatch Rule Admission, 2026-12-05

## Defect

Carrier and payment APIs often send epoch timestamps in milliseconds.
`time.Unix(sec, nsec)` takes seconds, so a millisecond value gives a date
tens of thousands of years ahead, and `time.UnixMilli(ms)` with a second
value gives a date in January 1970:

```go
at := time.Unix(event.TimestampMs, 0) // around the year 56,000
```

Either then sorts, expires or schedules wrongly without an error. The
[time package documentation](https://pkg.go.dev/time#Unix) defines `Unix`
in seconds and nanoseconds and `UnixMilli` in milliseconds.

This is a candidate added in a comment on DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

No Glippy rule, Staticcheck check or go vet analyzer reports a unit
mismatch at these constructors.

## Contract

`unix-time-unit-mismatch` reports:

- `time.Unix(x, 0)`, with a constant zero second argument, when `x` looks
  like milliseconds; and
- `time.UnixMilli(x)` when `x` looks like seconds.

The unit comes from the argument, looking through parentheses and
conversions such as `int64(v)`:

- the last word of an identifier or field name: `ms`, `millis`, `milli` or
  `milliseconds` for milliseconds and `sec`, `secs`, `seconds` or a
  trailing `Unix` for seconds, in camel case (`TimestampMs`, `SentMS`,
  `createdAtUnix`) or snake case (`elapsed_secs`);
- the JSON tag of a struct field, also through embedded fields, ending in
  `_ms`, `_millis` or `_milliseconds`, or `_sec`, `_secs` or `_seconds`;
  and
- a direct `t.UnixMilli()` or `t.Unix()` call on a `time.Time`.

A camel-case word must start at an upper-case letter, so `Items` or
`Terms` never reads as milliseconds.

## Near Misses

Not reported: names without a unit word, a field or variable named only
`unix`, `ms / 1000` and other arithmetic, a nonzero or non-constant
nanosecond argument, `time.UnixMilli(ms)`, `time.Unix(sec, 0)`,
`t.UnixNano()` and `Duration.Milliseconds()` results, other calls, and
`time.UnixMicro`. The fixtures in `internal/rulecatalog/time_units_test.go`
pin each case.

## False-Positive Boundary

A name can lie: a field called `ExpiresMs` that holds seconds is reported.
That is still a defect worth fixing at the name. A value already converted
by arithmetic, such as `ms / 1000`, is not reported.

## Preset

`suspicious`, with the correctness and suspicious categories. Every report
pairs a constructor with an argument that says it is in the other unit.
It starts outside `default` like the other new correctness rules.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the `time` functions and field tags. It
visits call expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The `use-matching-unix-constructor` suggestion rewrites
`time.Unix(x, 0)` to `time.UnixMilli(x)` and `time.UnixMilli(x)` to
`time.Unix(x, 0)`, keeping the package qualifier as written. It is a
suggestion because it changes the result, and it is withheld when the
replacement would remove a comment outside the argument. A fixed-source
test shows the replacements type-check.

## Frequency, Cost, And Dogfood

A read-only run with `--only=unix-time-unit-mismatch` over the same
modules (the private application monorepo at `ae64a43e27` and every local
`go-*` module) reported nothing. The rule guards a mistake that is easy to
make when a new carrier or payment integration arrives, and the hit run
shows it adds no noise to existing code.

The rule resolves the callee of each call and reads one argument name or
tag. The focused benchmark is `BenchmarkUnixTimeUnitMismatchPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
