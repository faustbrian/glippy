# Time Equality Rule Admission, 2026-12-05

## Defect

A `time.Time` holds a wall clock reading, an optional monotonic clock
reading and a location pointer. `==` and `!=` compare all three, so two
values that denote the same instant can compare unequal:

```go
start := time.Now()
stored := start.Round(0)       // what a database or JSON round trip returns
_ = start == stored            // false: start carries a monotonic reading
_ = start.UTC() == start.In(helsinki) // false: different locations
```

The [time package documentation](https://pkg.go.dev/time#Time) says so
directly: "Note that the Go == operator compares not just the time instant
but also the Location and the monotonic clock reading. ... In general,
prefer t.Equal(u) to t == u, since t.Equal uses the most accurate
comparison available and correctly handles the case when only one of its
arguments has a monotonic clock reading." The same page documents `IsZero`
as the test for the zero time.

This is candidate 1 of DEVELOP-6604 and the plain-equality half of
candidate 1 of DEVELOP-6614, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

No Glippy rule reports `==` on `time.Time`. `compare-for-equal` is about
`bytes.Compare`, and `net-ip-bytes-equal` about `net.IP`.
`invalid-time-parse-layout` and `time-layout` check layouts only.
Staticcheck and go vet have no such check.

## Contract

`time-equality` reports a binary `==` or `!=` when both operands have the
type `time.Time` (directly or through an alias), or when one has it and
the other is an interface, because that comparison also uses `==` on the
dynamic `time.Time`.

It offers a suggestion fix when both operands are `time.Time`:

- `a == b` becomes `a.Equal(b)` and `a != b` becomes `!a.Equal(b)`, with
  the receiver parenthesized when it is not a primary expression.
- A comparison with an empty `time.Time{}` literal becomes `t.IsZero()` or
  `!t.IsZero()`, with a message that says why: comparing with
  `time.Time{}` misses `time.Time{}.In(loc)`, a zero time in another
  location.

The decision on `t == time.Time{}`: it is reported, with the `IsZero`
fix, because it is a different test from `IsZero` for a zero time in a
non-UTC location, and `IsZero` is the documented test.

## Near Misses

Not reported: `Equal`, `Before` and other method calls; pointer
comparisons `&a == &b`; interface-to-interface comparisons; comparisons of
`Unix()` or other derived scalars; struct, array and map-key comparisons,
which `time-key-or-struct-equality` reports so that no expression is
reported twice; a comparison of a variable, field or index expression
with the same expression, though not of two calls such as
`time.Now() == time.Now()` or two literals; and a
comparison of a value with a chain of `UTC`, `Local`, `In`, `Round` or
`Truncate` calls on the same expression, such as `t == t.UTC()` or
`t != t.UTC().Truncate(time.Microsecond)`, or with a one-argument call
that takes it, such as `x != normalize(x)`. Those check the representation
on purpose: they ask whether a value is already canonical, and `Equal`
would make them always true. A comparison with a call on a different
expression that happens to share a name, such as `at != c.at.Round(0)`, is
reported. A defined type such as `type Stamp time.Time` has no `Equal`
method and is not reported. The fixtures in `internal/rulecatalog/time_equality_test.go` pin each
case, and a fixed-source test shows the suggestions type-check.

## False-Positive Boundary

Every report is a comparison that depends on the location and monotonic
reading. It is still correct when both sides are known to be canonical,
for example two values read from the same `timestamptz` column with the
same session time zone, or a stored value compared with a recomputed value
that went through the same normalizer. The rule cannot prove that, so those
comparisons need `Equal` or a reasoned suppression. A comparison that
deliberately checks the representation of two different expressions also
needs a suppression.

## Preset

`restriction`, with the correctness and suspicious categories. Every
report is a comparison that depends on the representation, which is
correct and detectable, but the hit run below found no production report
that is a defect: our code keeps times canonical and compares them with
`==` on purpose. Under the policy for correct but noisy rules it is
therefore opt-in, for teams that do not normalize every time.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits binary expressions, skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

The `use-time-equal` and `use-time-is-zero` fixes are suggestions, because
they intentionally change behavior for values with a monotonic reading or
another location. They keep operand evaluation order, parenthesize
non-primary receivers, and are withheld when the replacement would remove a
comment. No fix is offered for an interface operand.

## Frequency, Cost, And Dogfood

A read-only run with `--only=time-equality` over every Go module in the
private application monorepo at `ae64a43e27` (12 modules) and every module
under the local `go-*` checkouts (253 modules) reported 516 comparisons:
65 in production code and 451 in tests. Eight `go-*` modules did not load
because their local checkouts reference packages missing from sibling
checkouts; that is checkout drift, not a rule failure.

- 22 production reports compare a field with `time.Time{}` to test whether
  it is unset. `IsZero` is the documented test; the fix applies.
- 2 production reports are `go-temporal`'s `Period.Equal`, which compares
  locations on purpose and already carries a Staticcheck suppression with
  that reason. It needs the same reasoned Glippy suppression.
- 41 production reports compare values that are canonical by
  construction: replay and idempotency checks in `go-identity`, `go-sso`
  and `go-oauth-server` that compare a decoded record with the stored one,
  `go-workflow` histories that compare a stored due time with a recomputed
  canonical one, and the monorepo's `checkout`, `postal` and `track`
  services comparing values read back from Postgres. They are correct
  while both sides keep the same location. The four `checkout` reports
  compare `created_at` returned by an update with the value read earlier;
  that holds only while both reads use the same session time zone. No
  report is a confirmed defect, and `Equal` would be correct for each.
- The 451 test reports are assertions such as `if got != want` on times.
  They pass while both sides come from the same fixture and fail
  spuriously otherwise; `Equal` is the documented comparison.

Before the canonical-form and identical-operand exemptions the run
reported 22 more, all of the `t == t.UTC()` or `x != normalize(x)` kind,
which deliberately check the representation.

The rule does one type lookup per operand of each `==` or `!=`. The focused
benchmark is `BenchmarkTimeEqualityPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
