# Type Switch Reassertion Rule Admission, 2026-12-04

## Defect

A type switch that does not bind its value often asserts the value again in
a case:

```go
switch value.(type) {
case int:
	use(value.(int))
}
```

Binding the value with `switch value := value.(type)` gives it the case type
in every case that lists exactly one type, so the assertion repeats the case.
If the case and the assertion drift apart, the repeated assertion panics.

## Existing Coverage

This is Staticcheck S1034. The compiler and `go vet` accept the form.
gofmt's `-s` simplification and Glippy's modernize adapter do not cover it,
and no Glippy rule reports it. Staticcheck runs through golangci-lint in the
checkout, document, forex, identity, postal, rate and ship applications, and
through `make lint` in location and postal. The core, mcp and track
applications, the reusable modules and Glippy users have no such check.

## Contract

The rule visits type switches without an initializer or binding whose
switched value is an identifier, possibly parenthesized. In every case that lists exactly one
type it collects the type assertions in the case body. When each of them
asserts the switched identifier to the case type, they are reported; a case
with any other assertion, of another value or to another type, contributes
nothing, because such code often asserts two values to the same type for
symmetry. The rule reports the switch guard when at least one assertion was
collected and attaches each one as a related location. This matches
Staticcheck's selection.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's
testdata or added for the port: a switch that already binds its value, a
case that also asserts another value, a case that asserts to another type, a
case that asserts only another value, a call or parenthesized operand, a
selector operand, a switch with an initializer, a case that uses the value
without asserting it, assertions only in cases that list several types or
in the default case, and a nested type switch on the same value.

## False-Positive Boundary

Every report has at least one assertion that the binding makes redundant.
Cases with several types, the nil case and the default case are not
examined: the bound variable keeps the interface type there, so assertions
in them stay.

## Preset

The defect is redundancy rather than wrong behavior, so the rule joins the
`style` preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to compare case types with asserted types and to
resolve identifiers. It visits type switches, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe fix `bind-type-switch-value` inserts `value := ` before the guard
and replaces each reported assertion with the identifier. Go declares the
bound variable in each case's implicit block, so:

- in a case that lists one type, an identifier that referred to the switched
  variable now refers to the binding, which has the case type and the same
  dynamic value; a reported assertion of that type therefore becomes the
  binding itself;
- in a case that lists several types, the nil case and the default case, the
  binding has the switched value's own type and value, so assertions and
  other uses there keep their meaning;
- a declaration with the same name in a block nested inside a case shadows
  the binding, and an identifier that refers to it is never a reported
  assertion, so the binding captures nothing else; a declaration at the top
  level of a case body would instead redeclare the binding, so the fix is
  withheld then;
- Go rejects a binding only when no case uses it, and a fix always replaces
  at least one assertion with a use.

Staticcheck offers its fix whenever no case has an unrelated assertion.
Glippy withholds it in more cases where the result could fail to compile or
behave differently:

- a case that lists one type uses the value other than as the operand of a
  reported assertion, because that use would change type;
- a reported assertion is in comma-ok form, because `v, ok := value` does not
  compile;
- the switched value is a package-level variable, a named result, or a
  variable that the file assigns after its declaration or whose address it
  takes, because the bound copy could then differ from a later read of the
  variable;
- a case body declares the switched name at its top level, in any case,
  because Go declares the binding in that same block and the declaration
  would then fail to compile or assign to the binding;
- a comment between an assertion's operand and its type would be lost.

Fixture tests apply every offered fix, compare the result with the expected
source, and type-check it again.

## Frequency, Cost, And Dogfood

Staticcheck's S1034 testdata yields the same single positive in Glippy and
in Staticcheck 0.8.1, and an added fixture with shadowing, closures,
multi-type, nil and default cases and every withheld case matches
Staticcheck's 8 reports. A read-only run over 266 modules, the 12 under the private application
monorepo and the 254 reusable `go-*` and tool modules, reported
nothing for this rule.

Each visited switch walks its case bodies once, and a switch whose fix is
otherwise possible walks the file once to look for writes to the switched
variable. The focused benchmark is
`BenchmarkAssertionSimplificationsPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
