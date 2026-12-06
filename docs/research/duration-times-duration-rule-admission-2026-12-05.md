# Duration Times Duration Rule Admission, 2026-12-05

## Defect

`time.Duration` is an `int64` count of nanoseconds, so the product of two
durations compiles but multiplies their units too:

```go
timeout := cfg.Timeout * time.Second // cfg.Timeout is already 30 * time.Second
ctx, cancel := context.WithTimeout(ctx, timeout) // 30 billion seconds
```

The timeout, ticker or deadline then never fires. One operand of a duration
product should be a count, as in `time.Duration(n) * time.Second`. The
[time package documentation](https://pkg.go.dev/time#Duration) shows that
form for converting an integer number of units.

This is a candidate added in a comment on DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

The [durationcheck](https://github.com/charithe/durationcheck) linter
(v0.0.11) reports this. No Glippy rule does: `time-duration-unit` reports
bare integers passed to waiting APIs, and `duration-unit-suffix` is about
names. Staticcheck and go vet have no such check.

## Contract

`duration-times-duration` reports a binary `*`, and a `*=` assignment,
whose two operands both have the type `time.Duration`, when neither operand
is a count. An operand is a count when:

- it is a basic literal, or a parenthesized, unary or binary expression of
  counts;
- every identifier or selector in it refers to an object whose declared
  type is not `time.Duration`, such as an untyped constant or an `int`
  field (the expression itself is converted to `time.Duration`, so the
  declared type is what tells the units apart);
- it is a conversion, such as `time.Duration(n)`, of a count;
- it is a constant below one microsecond, such as a retry count declared
  as `const retries time.Duration = 3`, because no duration is written in
  nanoseconds that small;
- it is a quotient whose divisor is a duration, as in
  `(d + time.Second - 1) / time.Second`, which counts the divisor's unit;
  or
- it is a variable or field, not a constant, whose name gives the unit
  of the time package constant it is multiplied by, as in
  `milliseconds * time.Millisecond` or `cfg.TimeoutSeconds * time.Second`:
  a count kept in a `time.Duration` whose name states the unit. The name's
  unit is read first and then compared: the last two words decide when
  they name any unit, else the last word, so `waitMilliSeconds` is in
  milliseconds and `waitMilliSeconds * time.Second` is reported. A unit
  word after `per` is a rate, as in `budgetPerSecond`, and gives no unit.
  A single unit word after `micro` or `nano`, as in `SentMicroSec`, is in
  microseconds or nanoseconds. The bare word `min` gives no unit,
  because `RetryMin` usually means a minimum; the bare word `sec` reads
  as seconds, so `cfg.PollSec * time.Second` is not reported.

Any other expression is a count when its type is not `time.Duration`.

## Near Misses

Not reported: `2 * time.Second`, `retries * d` with a small constant
duration, `milliseconds * time.Millisecond`, `foo * time.Second` with an untyped
constant, `time.Duration(n) * time.Second` and nested arithmetic inside
the conversion, `d * 2`, `d / time.Second`, rounding to whole seconds with
`d / time.Second * time.Second`, `timeoutSec * time.Second`, sums, and
`*=` with a count. Reported:
`time.Duration(d) * time.Second` when `d` is already a duration, a
duration halved with `d / 2` and then multiplied by a unit, index and type
assertion operands of type `time.Duration`, call results, a named count
multiplied by a different unit or by a variable, a duration constant
such as `timeoutSeconds` or `time.Second` multiplied by a unit, a rate
such as `budgetPerSecond * time.Second`, `cfg.RetryMin * time.Minute`,
`time.Microsecond * d`, and aliases of the type.

## Parity With durationcheck

On durationcheck's own fixture the rule reports exactly the 18 lines
durationcheck marks and none of its valid cases. It differs in two
documented ways: it recognizes the `time.Duration` conversion through the
type checker, so a renamed import of `time` works, and it treats three more
operands as counts: a quotient by a duration, which removes the rounding
false positive found in the hit run below, a constant below one
microsecond, and a variable named for the unit it is multiplied by.

## False-Positive Boundary

A count kept in a `time.Duration` whose name does not state its unit,
such as `n := time.Duration(3)` multiplied by a variable duration, is
reported, as durationcheck reports it. The product is correct, but the
count's type claims a unit it does not have; an integer type, a name that
states the unit, or a reasoned suppression resolves the report.

## Preset

`suspicious`, with the correctness and suspicious categories. The finding
is almost always a real unit error, but adding it to `default` is an
adoption-affecting change, so it starts where the `strict` and `pedantic`
profiles enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits binary expressions and assignments, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

None: whether to drop a unit or convert a count depends on where the unit
was meant to be applied.

## Frequency, Cost, And Dogfood

A read-only run with `--only=duration-times-duration` over every Go module
in the private application monorepo at `ae64a43e27` (12 modules) and every
module under the local `go-*` checkouts (253 modules) reports nothing, and
so does a run over Glippy itself. Eight `go-*` modules did not load because
their local checkouts reference packages missing from sibling checkouts;
that is checkout drift, not a rule failure.

Earlier versions of the rule reported five expressions there, all correct
code, which shaped the count exemptions: four `go-identity/http`
statements of the form `(retry + time.Second - 1) / time.Second *
time.Second`, which round up to whole seconds, and a
`go-concurrency-limit` test that multiplies a `milliseconds` variable from
a `[]time.Duration` by `time.Millisecond`. durationcheck reports all five.

No existing defect was found, so the rule is preventive. The mistake it
targets is the one DEVELOP-6614's comment describes: configuration in our
services is decoded into `time.Duration` fields, such as `30s` read as
`30 * time.Second`, and multiplying such a field by a unit again at the
call site compiles and gives a timeout that never fires. The empty hit run
shows the rule costs nothing to adopt.

The rule looks at the operand types of each multiplication, and walks an
operand only when both are durations. The focused benchmark is
`BenchmarkDurationTimesDurationPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
