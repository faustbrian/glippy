# Shadowed Predeclared Rule Admission, 2026-12-04

## Defect

A declaration named after a predeclared identifier hides it for the rest of
its scope:

```go
func clamp(value int, limits Limits) int {
	max := limits.Max
	// ... later in the same scope:
	return min(value, max) // max(…) is no longer callable here
}
```

The Uber Go Style Guide's
[Avoid Using Built-In Names](https://github.com/uber-go/guide/blob/master/style.md#avoid-using-built-in-names)
rule calls this out: shadowing compiles, but later code that needs the
builtin either fails to compile far from the cause or, when the shadowing
value happens to fit, silently uses the local. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) ranks it 11th.

## Existing Coverage

The compiler accepts any declaration of a predeclared name. `go vet`'s
`shadow` analyzer is off by default and ignores the universe scope.
Staticcheck has no check for it. No Glippy rule covers it.

## Contract

The rule reports the declaring identifier of every object in a lexical scope
whose name is a `types.Universe` name: variables, constants, types, type
parameters, functions, parameters, results, receivers, range and `select`
variables, the symbolic variable of a type switch, and import names. An
import without a name is reported at its path when the imported package's
own name is predeclared, because go/types records that name only in
`Implicits`.

## Near Misses

These do not report, and each has a fixture: struct fields, embedded fields,
methods, interface methods and their parameters, labels, parameters and
results of function types and of function-typed parameters, uses of
builtins such as `len`, `cap`, `min`, `max`, and `error`, and the receiver, type parameters, and parameters of a declaration
without a body, which an assembly file implements. Such a declaration's own
name is still reported, because it is declared in the package scope.

## False-Positive Boundary

Every report is a real shadowing declaration. Whether it is harmful depends
on whether the builtin is needed later in the scope, which the rule does not
judge, so the survey's medium false-positive estimate applies and the rule
stays in the opt-in `pedantic` preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell declarations from uses and to separate fields,
methods, and labels from scoped objects. It visits each file once, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Choosing a replacement name is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application monorepo's `apps`
and the local `go-*` checkouts reported 11 production declarations in the
monorepo and 209 in golib, plus 186 in tests. The survey's syntactic estimate
was 10 / 211. Production names are `copy` (110), `max` (55), `min` (15),
`close` (14), `comparable` (10), `cap` (9), `any` (3), `new` (2), and
`complex` (2); 137 sit in go-identity. Sampled hits, such as `copy :=
slices.Clone(...)`, `var any byte`, and `comparison, comparable :=`, are real
instances of the guideline. None is a defect: each compiles, so no shadowed
builtin is used later in its scope.

The rule walks each file once with constant work per identifier and one
lookup in the universe scope. The focused benchmark is
`BenchmarkShadowedPredeclaredPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset and does not change the
default preset or any existing rule, so it is a minor change.
