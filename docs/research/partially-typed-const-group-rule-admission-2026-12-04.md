# Partially Typed Const Group Rule Admission, 2026-12-04

## Defect

A type on the first constant of a group does not carry over to later
constants that have their own values:

```go
const (
	Red Color = 1
	Green     = 2 // untyped, not a Color
)
```

Staticcheck reports this as SA9004. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks constant groups, and `go vet` accepts them.

## Contract

Within a parenthesized `const` declaration, the rule splits specifications
into groups on consecutive lines. It reports the first specification of a
group of two or more when the first has an explicit type and every later one
has no type, one name, and one literal value, optionally behind a unary
operator, convertible to the first constant's type.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests:
`iota` continuations, groups where a later constant has its own type,
groups split by a blank line, a later value of another kind such as a string
after an int, multi-name specifications, values computed from other
constants, and `var` groups.

## Parity With Staticcheck

On Staticcheck's SA9004 fixture the rule reports exactly Staticcheck's positives.

## Preset

The rule joins the `pedantic` preset with the suspicious category. Every hit
in the dogfood run below was deliberate, so in our code the pattern is a
convention to make explicit rather than a probable bug. Writing the type on
each constant, or splitting the group with a blank line, states the intent.
Only the `pedantic` profile enables the whole group.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to check convertibility. It visits general declarations. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

The suggestion fix `type-every-constant` writes the first constant's type
after every later name, as Staticcheck's fix does. It is a suggestion,
because the author may have meant the later constants to stay untyped.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported seven groups: `go-jsonrpc/client.go`, `go-queue/managementhttp/status.go`,
`go-tabular/spreadsheet.go`, two in `go-xsd`, and two in the location
application. Every one is deliberate: an `int64` byte limit followed by
untyped count limits, such as `defaultMaxBytes int64 = 4 << 20` and
`defaultMaxItems = 1024`. None is a defect. Six `go-*` modules did not load
because their local dependencies are out of step, so they were not checked.
Each group costs a pass over its specifications. The focused benchmark for this batch is
`BenchmarkDeadLogicRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `pedantic` preset. It does not change the
`default` preset or the `default`, `recommended`, or `strict` profiles, so it
is a minor change. The `pedantic` profile now includes it.
