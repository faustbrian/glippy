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

- the last one or two words of an identifier or field name, split at
  camel-case and snake-case boundaries and lowercased: a millisecond word
  (`ms`, `msec`, `msecs`, `milli`, `millis`, `millisec`, `millisecs`,
  `millisecond` or `milliseconds`) for milliseconds, a second word (`sec`,
  `secs`, `second` or `seconds`) for seconds, and a trailing `Unix` after
  another word for seconds. The last two words are checked first, so
  `MilliSeconds`, `MSec` and `milli_seconds` read as milliseconds, and a
  microsecond or nanosecond word, such as `WaitUsec`, or a unit word after
  `micro` or `nano`, such as `SentMicroSec` or `nano_secs`, reads as
  neither. A unit word after `per` is a rate and gives no unit;
- the JSON tag of a struct field, also through embedded fields, read the
  same way except that `unix` never implies seconds in a tag. A tag
  decides before a trailing `Unix` word, so `CreatedUnix` tagged
  `created_ms` reads as milliseconds; and
- a direct `t.UnixMilli()` or `t.Unix()` call on a `time.Time`.

Words split at upper-case boundaries, with an upper-case run kept
together, so `Items` or `Terms` never reads as milliseconds and
`HTTPServerSec` reads as seconds.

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
`go-*` module) reports nothing, and so does a run over Glippy itself.

No existing defect was found, so the rule is preventive. The monorepo's
services already decode carrier and payment payloads with millisecond
durations and timings, such as `duration_ms` fields, and none constructs a
time from a millisecond epoch yet; the next integration that does is the
case DEVELOP-6614's comment describes, where `time.Unix(ms, 0)` gives a
date tens of thousands of years ahead with no error. The empty hit run
shows the rule adds no noise to existing code.

The rule resolves the callee of each call and reads one argument name or
tag. The focused benchmark is `BenchmarkUnixTimeUnitMismatchPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
