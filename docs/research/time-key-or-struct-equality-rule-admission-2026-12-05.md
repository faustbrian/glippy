# Time Key Or Struct Equality Rule Admission, 2026-12-05

## Defect

Map lookups and `==` on structs and arrays compare a contained `time.Time`
with `==`, which includes its location and monotonic clock reading. Keys or
values that denote the same instant then miss each other:

```go
type slot struct {
	Carrier string
	At      time.Time
}

seen := map[slot]bool{{Carrier: "carrier-a", At: time.Now()}: true}
_ = seen[slot{Carrier: "carrier-a", At: storedAt}] // false for the same instant
```

The [time package documentation](https://pkg.go.dev/time#Time) warns that
`Time` values "should not be used as map or database keys without first
guaranteeing that the identical Location has been set for all values,
which can be achieved through use of the UTC or Local method, and that the
monotonic clock reading has been stripped by setting t = t.Round(0)".

This is candidate 1 of DEVELOP-6614, which builds on the plain-equality
rule from DEVELOP-6604, in the
[scaling and stability queue](../rule-roadmap.md#scaling-and-stability-queue).

## Existing Coverage

`time-equality`, admitted in the same change, reports `==` and `!=` whose
operands are `time.Time` themselves. No rule reports a `time.Time` hidden
in a struct, an array or a map key. Staticcheck and go vet have no such
check.

## Contract

`time-key-or-struct-equality` reports:

- `==` and `!=` whose operand type is a struct or array, other than
  `time.Time` itself, that holds a `time.Time` by value directly or through
  nested struct fields and array elements;
- every map type expression whose key type is `time.Time` or holds one
  that way, wherever it is written: declarations, `make`, literals and
  named map types; and
- an index expression on a map whose named type is declared in another
  package and has such a key, because that package's type declaration is
  not visible in the current one.

Pointers and interfaces inside a struct are not followed, because `==`
compares them by identity or by dynamic value, not by a contained `Time`.
The message names the compared or key type. No fix is offered: whether to
normalize, key by Unix time or compare field by field is a design choice.

## Near Misses

Not reported: structs without a `time.Time`, or with one only behind a
pointer; recursive structs; `map[string]time.Time` and `map[*time.Time]T`;
ordered comparisons; index expressions on maps whose type is written in the
current package, which is reported once at its type expression; index
expressions on named slices or maps without a time key from other
packages; and direct `time.Time` comparisons, which `time-equality`
reports. The fixtures in `internal/rulecatalog/time_equality_test.go` pin
each case.

## False-Positive Boundary

Code that normalizes every key or field before storing it, for example with
`UTC().Truncate(time.Microsecond)` at every constructor, compares correctly
with `==`. The rule cannot prove that every path normalizes, so it reports
those uses too, and they need a reasoned suppression. Struct `==` is also
common in idempotency and replay checks that compare two values decoded
from the same storage, which are canonical by construction.

## Preset

`restriction`. The reports are correct and detectable, but the dogfood run
below shows that most uses are deliberate comparisons of values that are
canonical by construction, so the rule is opt-in, as the rejection policy
for noisy but correct rules asks. Teams that do not normalize every time
can enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits binary expressions, map types and index
expressions, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None, as above.

## Frequency, Cost, And Dogfood

A read-only run with `--only=time-key-or-struct-equality` over the same
modules as `time-equality` (the private application monorepo at
`ae64a43e27` and every local `go-*` module) reported 1,207 expressions:
261 in production code and 946 in tests.

- No map anywhere is keyed by a bare `time.Time`.
- 10 map types are keyed by a struct that holds a `time.Time`, 7 of them in
  production: the monorepo's application A legacy migration keys maps by
  `TrackingIdentifierQuery` and a local `identifierScope`, both of which hold a
  validity time read from the legacy database. They are correct while every key
  comes from the same reader with the same location; that is not proved here, so
  they are recorded as unconfirmed suspicions, not defects.
- 254 production reports compare whole structs with `==` or `!=`, almost all in
  `go-identity`, `go-sso`, `go-scim`, `go-organization` and `go-rate-limit`
  replay and idempotency checks that compare a decoded plan, proof or record
  with the stored one. Both sides are canonical by construction, so these are
  correct uses; the monorepo's 29 are the same kind in application A and
  application B migration code.
- The 946 test reports are struct assertions such as `if got != want`.

The volume of deliberate, correct comparisons is why the rule is opt-in.

The rule walks the fields of each compared or key type once per expression.
The focused benchmark is
`BenchmarkTimeKeyOrStructEqualityPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the `restriction` preset. It changes no
preset or profile that is enabled by default, so it is a minor change.
