# Context Grows In Loop Rule Admission, 2026-12-06

## Defect

A context derived from itself inside a loop and stored back gains one layer
per iteration:

```go
for _, item := range items {
	ctx = context.WithValue(ctx, itemKey, item)
	process(ctx)
}
```

Every layer keeps the previous one alive, so memory grows with the
iteration count, and each `ctx.Value` lookup walks the whole chain. With
`WithCancel` or `WithTimeout`, the parent also tracks every child until it is
canceled. A long-running loop slows down and leaks.

## Existing Coverage

This is golangci-lint's fatcontext, which five monorepo applications run
(strict-rules survey, DEVELOP-6416, rank 9). DEVELOP-6712 brings it into
Glippy. `context-cancel-leak` reports a cancel function that is never
called, not a chain that grows.

## Contract

Inside the body of a `for` or `range` loop, the rule reports an assignment
with `=` whose single right-hand side is a call returning
`context.Context`, as its only or first result, when the first left-hand
operand is a local `context.Context` variable declared outside the loop and
that same variable is passed to the call. Statements of nested loops are
judged by those loops, and function literals are skipped.

## Near Misses

Each has a fixture: a context declared inside the loop, a call derived from
another context, a call that does not return a context, a call returning a
concrete type that embeds `context.Context`, a struct field, a parallel
assignment, a function literal inside the loop, and the same derivation
after the loop. Reported cases include `WithValue`, `WithTimeout` with its
cancel function, a tracer's `Start` returning `(context.Context, func())`,
`WithoutCancel` in a nested loop, and a context passed as a value argument.

## False-Positive Boundary

A report is a variable that holds, after the iteration, a context built
from its value before the iteration, so the chain grows unless the loop
resets the variable first or leaves right after. Both are known limitations.

## Preset

Every report is a real growth, so the rule joins `suspicious`, with the
performance category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `context.Context`. It visits loops, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered: renaming the derived context changes every later use in
the loop body.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo and the reusable
`go-*` modules reported 2 findings, both in go-fault-injection, which
derives the operation context once per injected cancel or deadline fault;
the chain grows with the fault count, which is small. go-identity and
go-passkey failed to load in the local checkout. The survey estimated 84
test hits with a syntactic count; this run, which resolves the variable's
declaration, found none in test files.

The rule walks each loop body once. The focused benchmark is
`BenchmarkContextGrowsInLoopPackageAnalysis`.

## Compatibility

`suspicious` is not in the default preset; the strict and pedantic profiles,
which enable it, now include the rule. No monorepo code is reported. It is a
minor change.
