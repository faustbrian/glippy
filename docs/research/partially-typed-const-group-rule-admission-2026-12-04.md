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
group of two or more when the first has an explicit type, every later one
has no type, and every one, the first included, has one name and one
literal value, optionally behind a unary operator, convertible to the first
constant's type.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests:
`iota` continuations, groups where a later constant has its own type,
groups split by a blank line, a later value of another kind such as a string
after an int, multi-name specifications, values computed from other
constants, and `var` groups. Groups whose first value is not a literal, such
as `4 << 20` or `iota`, or whose first specification has several names, do
not report either.

## Parity With Staticcheck

On Staticcheck's SA9004 fixture the rule reports exactly Staticcheck's positives.

## Preset

The rule joins the `suspicious` preset with the suspicious category. A group
like this is usually a mistake, but it is a dubious construct rather than a
certain bug, and adding a rule to the default preset is an adoption-affecting
change under the compatibility policy. The `strict` and `pedantic` profiles
enable `suspicious`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to check convertibility. It visits general declarations. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

The suggestion fix `type-every-constant` writes the first constant's type
after every later name, as Staticcheck's fix does. It is a suggestion,
because the author may have meant the later constants to stay untyped. It is
offered only when every later value fits the type, such as no `-1` for a
`uint`, using the 32-bit range for `int`, `uint`, and `uintptr`.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. An earlier draft that skipped the checks on the first
constant reported seven groups whose first value was an expression such as
`4 << 20`, all deliberate `int64` byte limits beside untyped counts, which
Staticcheck does not report either. Six `go-*` modules did not load because
their local dependencies are out of step (`go-identity/oauth`,
`go-identity/reference`, `go-passkey`, and the three `go-scim` modules), so
they were not checked. Each group costs a pass over its specifications. The
focused benchmark for this batch is `BenchmarkDeadLogicRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
