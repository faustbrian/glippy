# Redundant Type Assertion Rule Admission, 2026-12-04

## Defect

A type assertion to the interface type the value already has can only fail
when the value is nil:

```go
var reader io.Reader = source
use(reader.(io.Reader))
```

Such an assertion is usually left over from a time when the value had
another type. When the intent is a nil check, a comparison with nil states it
directly instead of relying on the assertion to panic or report false.

## Existing Coverage

This is Staticcheck S1040. The compiler and `go vet` accept the form.
gofmt's `-s` simplification and Glippy's modernize adapter do not cover it.
`impossible-type-assertion` reports assertions that can never succeed,
`failed-type-assertion-value` reports reads of the zero value after a
failed assertion, and `unnecessary-conversion` reports identity
conversions; none of them reports an assertion to the operand's own type,
and each keeps its findings. Staticcheck runs through golangci-lint in the
checkout, document, forex, identity, postal, rate and ship applications, and
through `make lint` in location and postal. The core, mcp and track
applications, the reusable modules and Glippy users have no such check.

## Contract

The rule reports a type assertion `x.(T)`, at its source range, when `T` is
an interface type and is identical under `go/types` to the type of `x`,
including through aliases. Type switch guards are not reported, as in
Staticcheck.

## Near Misses

These do not report, and each has a fixture: assertions to a wider or
narrower interface, assertions from `any` to another interface or a concrete
type, assertions from an interface to a concrete type, a comma-ok assertion
to another interface, type switch guards and cases of the operand's own
type, and assertions to a type parameter.

## False-Positive Boundary

Every report is an assertion that cannot change the value's type and fails
only for nil. The rule compares types exactly: an alias of the operand's
type is reported, while a different named interface with the same methods
is not, because the two types are not identical.

## Preset

The assertion is noise or a disguised nil check rather than a defect, so the
rule joins the `style` preset with the style and maintainability categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to compare the asserted and operand types. It visits
type assertions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. A single-value assertion of a nil interface value
panics and a comma-ok assertion reports false, so removing the assertion
changes behavior whenever the value can be nil, and the rule cannot prove
that it is not. Staticcheck offers no fix either.

## Frequency, Cost, And Dogfood

Staticcheck's S1040 testdata yields the same 17 positives in Glippy and in
Staticcheck 0.8.1. A read-only run over 266 modules, the 12 under the private application
monorepo and the 254 reusable `go-*` and tool modules, reported 2
assertions, both real: a comma-ok assertion of an `ast.Expr` element to
`ast.Expr` in Glippy's own analysis package, and a test in an identity
module that asserts a field to its own interface type.

Each visited assertion does constant work. The focused benchmark is
`BenchmarkAssertionSimplificationsPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
