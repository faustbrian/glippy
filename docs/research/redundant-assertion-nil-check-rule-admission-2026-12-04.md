# Redundant Assertion Nil Check Rule Admission, 2026-12-04

## Defect

A comma-ok type assertion on a nil interface value always fails, so a nil
check next to its `ok` result repeats what `ok` already says:

```go
if _, ok := value.(fmt.Stringer); ok && value != nil {
}
```

The same holds when the nil check wraps the assertion:

```go
if value != nil {
	if _, ok := value.(fmt.Stringer); ok {
	}
}
```

The extra check suggests that `ok` can be true for a nil value, which it
cannot, and in the nested form it adds a level of indentation.

## Existing Coverage

This is Staticcheck S1020. The compiler and `go vet` accept both forms.
gofmt's `-s` simplification and Glippy's modernize adapter do not cover it.
Glippy's `redundant-nil-check` covers nil checks implied by `len`, not by a
type assertion. Staticcheck runs through golangci-lint in the checkout,
document, forex, identity, postal, rate and ship applications, and through
`make lint` in location and postal, so those applications already enforce
S1020. The core, mcp and track applications, the reusable modules and Glippy
users have no such check.

## Contract

The rule visits if statements and reports two shapes, as Staticcheck does:

- an if statement whose initializer is `_, ok := x.(T)` or `_, ok = x.(T)`,
  with `x` and `ok` identifiers, and whose condition is `ok && x != nil` or
  `x != nil && ok`; the report covers `x != nil`;
- an if statement without an initializer, and without an else branch or
  with an empty one, whose condition is `x != nil` and whose only statement
  is an if statement with that initializer, the condition `ok`, and no else
  branch or an empty one; the report covers the outer `x != nil`.

Parentheses around the condition, its operands or the assertion are ignored,
as Staticcheck's pattern matcher ignores them.

Staticcheck reports both shapes at the if keyword of the statement that
holds the assertion. Glippy reports the redundant comparison itself, which
is the text the fix removes. The positives are the same, with one
deliberate difference: Staticcheck also matches a labeled inner if
statement, which Glippy leaves alone because the label would have to move
with it.

## Near Misses

These do not report, and each has a fixture adapted from Staticcheck's
testdata or added for the port: `x != nil || ok`, `x != nil && !ok`,
`x == nil && ok`, `nil != x`, a nil check of
another value, an assertion that binds its value (`v, ok :=`), a selector
operand such as `h.value`, an initializer that is not a comma-ok assertion,
`_, _ = x.(T)`, a nil identifier that is not the predeclared `nil`, and in
the nested form an inner else branch with statements, a statement after the
inner if, an outer `x == nil`, an inner `!ok`, an outer check of another
value, an inner assertion of another value, an outer else branch with
statements, and an outer body without an inner if.

## False-Positive Boundary

Every report is a nil check whose removal cannot change which branch runs:
the type assertion fails for a nil interface, so `ok` is false whenever
`x` is nil. The comparison reads an identifier and has no side effects, so
dropping it changes no evaluation.

## Preset

The defect is redundancy rather than wrong behavior, so the rule joins the
`style` preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve identifiers to their objects and to tell the
predeclared `nil` from a shadowing declaration. It visits if statements,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `remove-assertion-nil-check` replaces the condition with `ok`
in the first shape. In the nested shape it replaces the outer if statement
with the inner one, moved out one level of indentation. Removing the outer
check is safe because the assertion has no side effects and a failed
comma-ok assertion takes no branch.

The fix is withheld when it would drop a comment. It is not offered for the
nested shape when the inner initializer assigns an existing `ok` with `=`,
because removing the outer check would then assign `ok` when the value is
nil and later reads of `ok` could change. It is also not offered when the
inner statement holds a multi-line raw string literal, whose text would
change, or a line that does not carry the inner indentation. Fixture tests
apply every offered fix, compare the result with the expected source, and
type-check it again.

## Frequency, Cost, And Dogfood

Staticcheck's S1020 testdata yields the same 4 positives in Glippy and in
Staticcheck 0.8.1, and an added fixture with the withheld cases matches
Staticcheck's 5 reports. A read-only run over 266 modules, the 12 under the private application
monorepo and the 254 reusable `go-*` and tool modules, reported nothing for this rule. Most applications already run Staticcheck, so the rule is mainly
preventive for the others and for Glippy users.

Each visited if statement does constant work. The focused benchmark is
`BenchmarkAssertionSimplificationsPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
