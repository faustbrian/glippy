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
- it is a conversion, such as `time.Duration(n)`, of a count; or
- it divides by a duration, as in `(d + time.Second - 1) / time.Second`,
  which counts the divisor's unit.

Any other expression is a count when its type is not `time.Duration`.

## Near Misses

Not reported: `2 * time.Second`, `foo * time.Second` with an untyped
constant, `time.Duration(n) * time.Second` and nested arithmetic inside
the conversion, `d * 2`, `d / time.Second`, rounding to whole seconds with
`d / time.Second * time.Second`, sums, and `*=` with a count. Reported:
`time.Duration(d) * time.Second` when `d` is already a duration, a
duration halved with `d / 2` and then multiplied by a unit, index and type
assertion operands of type `time.Duration`, and aliases of the type.

## Parity With durationcheck

On durationcheck's own fixture the rule reports exactly the 18 lines
durationcheck marks and none of its valid cases. It differs in two
documented ways: it recognizes the `time.Duration` conversion through the
type checker, so a renamed import of `time` works, and it treats division
by a duration as a count, which removes the rounding false positive found
in the hit run below.

## False-Positive Boundary

A count kept in a variable of type `time.Duration`, such as a
`[]time.Duration` of millisecond numbers multiplied by
`time.Millisecond`, is reported, as durationcheck reports it. The product
is correct, but the count's type claims a unit it does not have; giving it
an integer type, or a reasoned suppression, resolves the report.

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
module under the local `go-*` checkouts (253 modules) reported one
expression. Eight `go-*` modules did not load because their local
checkouts reference packages missing from sibling checkouts; that is
checkout drift, not a rule failure.

- `go-concurrency-limit/simulation_test.go` multiplies a range variable
  over `[]time.Duration` that holds millisecond counts by
  `time.Millisecond`. The result is right, but the slice's type claims a
  unit its values do not have; it is the documented false-positive
  boundary and needs an integer slice or a suppression.

The first run, before division by a duration counted as a count, also
reported four `go-identity/http` statements of the form
`(retry + time.Second - 1) / time.Second * time.Second`, which round up to
whole seconds correctly. durationcheck reports those too; this rule does
not. The monorepo reported nothing.

The rule looks at the operand types of each multiplication, and walks an
operand only when both are durations. The focused benchmark is
`BenchmarkDurationTimesDurationPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
