# Yoda Condition Rule Admission, 2026-12-05

## Convention

A Yoda condition puts the constant first:

```go
if 0 == count {
	return
}
```

Languages where assignment is an expression use this order so that a
mistyped `if (count = 0)` fails to compile. Go already rejects an assignment
in a condition, so the order only makes the comparison read backwards.
Staticcheck reports this as ST1017. This is part of the
[Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule checks operand order in comparisons, and `go vet` accepts it.

## Contract

The rule reports an `==` or `!=` comparison whose left operand is a constant
written without any identifier, such as `0`, `""`, `-1`, `1.5`, or
`(1 << 3)`, and whose right operand is not such a constant. This is
Staticcheck's `TrulyConstantExpression` test: the expression has a constant
value and contains no identifier.

## Near Misses

These do not report, and each has a fixture. From Staticcheck's tests:
comparisons between two literal constants such as `"" == ""`, and ordering
comparisons such as `0 > y`. Added for this rule: named constants on the left
such as `maxSize == y`, constants that call a builtin such as
`len("abc") == y`, and comparisons already written with the constant on the
right.

## Parity With Staticcheck

On the fixture, Staticcheck v0.8.1 and the rule report the same eleven
comparisons, including a comparison nested in another's operand and a
comparison used as the left operand of another.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for constant values. It visits binary expressions,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe `swap-yoda-operands` fix exchanges the two operands' source text.
Equality is symmetric and Go evaluates a constant operand without side
effects, so the swap keeps the result. Comments between the operands stay in
place. Comparisons group left to right, so a left operand that is itself a
comparison, as in `0 == 0 == b`, is parenthesized when it moves right:
`b == (0 == 0)`. When a reported comparison sits inside the right operand of
another, only the inner one offers a fix, because the two swaps would
overlap; a second fix run then fixes the outer one. A fixture checks the
whole fixed file, which compiles.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo, the 139
golib modules and Glippy itself found no reports, so the rule is preventive.
Six golib modules did not load in that checkout because of in-progress
cross-module changes: `go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and `go-scim` with its `organization` and `postgres` modules.
Each comparison costs one constant lookup and a walk of the left operand.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
