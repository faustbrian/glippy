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

The rule is modeled on golangci-lint's fatcontext, which five applications
in the external application codebase run (strict-rules survey, DEVELOP-6416,
rank 9). DEVELOP-6712 brings it into
Glippy. `context-cancel-leak` reports a cancel function that is never
called, not a chain that grows.

## Contract

Inside the body of a `for` or `range` loop, the rule reports an assignment
with `=` whose single right-hand side is a call returning
`context.Context`, as its only or first result, when the first left-hand
operand is a local `context.Context` variable declared outside the loop and
that same variable is passed to the call. Statements of nested loops are
judged by those loops, and function literals are skipped.

The loop body is walked in order. An assignment is not reported when,
earlier or later in the same iteration, the variable is set from an
expression that does not mention it, as in `ctx = r.Context()` or
`ctx = base`, because the chain then starts afresh each time; later
derivations from that reset value are not reported either. Nor is it
reported when a later statement, in its own list or an enclosing one inside
the loop, always leaves the loop, following the language's terminating
statements: a `return`, a `panic`, `os.Exit`, `log.Fatal`,
`runtime.Goexit` or a test's `Fatal`, `FailNow` or `Skip` method, a `goto`,
`break` or `continue` to a label outside the loop body other than a
`continue` to the loop's own label, an unlabeled `break` outside a `switch` or `select`, and an `if`,
`switch` or `select` whose branches all leave. A `break` inside a `switch`
or `select`, or a jump to a label inside the loop, does not count.

## Differences From fatcontext

Unlike fatcontext, the rule reports any call that returns a context, such as
a tracer's `Start`, and a context passed as a value argument, and it does
not report a context stored in a struct field.

## Near Misses

Each has a fixture: a context declared inside the loop, a call derived from
another context, a call that does not return a context, a call returning a
concrete type that embeds `context.Context`, a struct field, a parallel
assignment, a function literal inside the loop, the same derivation after
the loop, a reset from another context or from `context.WithCancel` before
the derivation, a second derivation after a reset, a reset after the
derivation, and a derivation followed by `return`, `goto`, `panic`,
`os.Exit`, `log.Fatal`, `(*log.Logger).Fatalf`, `runtime.Goexit`,
`(*testing.T).FailNow`, a plain
`break`, a labeled `break` out of an enclosing loop, `continue` to an outer
label from an inner loop, an `if`/`else`, a `switch` with a `default` or a
`select` whose branches all leave, including in blocks, `if` statements
with init and else, switches and type switches.
Reported cases include a derivation followed by a `select` whose clause
continues the loop's own label, and a derivation followed by a `break` that
ends only a
`switch` or `select`, a `goto` to a label inside the loop, a `switch`
without `default` and an `if`/`else if` without `else` whose branches
return, `WithValue`, `WithTimeout` with its
cancel function, a tracer's `Start` returning `(context.Context, func())`,
`WithoutCancel` in a nested loop, and a context passed as a value argument.

## False-Positive Boundary

A report is a variable that holds, after the iteration, a context built
from its value at the start of the iteration, and the iteration can go on to
the next one, so the chain grows. Some growing derivations are not
reported, which costs only missed findings: one followed by a conditional
`continue` before the statement that leaves or the later reset, and one
followed by a `break`
or labeled `continue` out of an inner loop when the context is declared
outside an enclosing loop, which then runs the inner loop again.

## Preset

Every report is a chain that grows across iterations, so the rule joins
`suspicious`, with the performance category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `context.Context`. It visits loops, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered: renaming the derived context changes every later use in
the loop body.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase and the reusable
`go-*` modules reported 2 findings, both in go-fault-injection, which
derives the operation context once per injected cancel or deadline fault;
the chain grows with the fault count, which is small. go-identity and
go-passkey failed to load in the local checkout. The survey estimated 84
test hits with a syntactic count; this run, which resolves the variable's
declaration, found none in test files.

The rule walks each loop body once. The focused benchmark is
`BenchmarkContextGrowsInLoopPackageAnalysis`.

## Function Literals And Fields, 2026-12-07

DEVELOP-6743 brings the rule to fatcontext's coverage. A function literal
that derives a context it captures from outside and stores it back grows
the chain on every call, so its body is walked like a loop body, with the
same resets but without the leaving statements, since returning from one
call does not undo the assignment. A literal called where it is written,
including with `go` or `defer` and through parentheses, or passed to
`(*sync.Once).Do`, `sync.OnceFunc`, `OnceValue`, `OnceValues` or a test's
`Cleanup`, runs at most once each time it is evaluated and is skipped. A
literal called where it is written inside a loop does grow the captured
context once per iteration; it is skipped all the same, a known limitation,
because reporting it would need the loop's resets as well. A context field reached through
a variable, as in `s.ctx = context.WithValue(s.ctx, ...)`, counts like a
variable, in loops and literals. Selecting another field of the variable,
as in `s.ctx = s.root`, does not mention `s.ctx`, so it resets it; any other
use of the variable, such as passing it to a call, counts as a mention.
Assigning the variable itself, as in `n = n.next`, resets every field
reached through it; a rebinding in a `for` statement's post statement or a
range with `=` is not seen, a known limitation. The parent of each node comes from one walk of the
file per run.

Fixtures cover a field in a loop and in a
literal, a captured variable in a stored literal, a loop inside a returned
literal, and a field whose variable is passed to a call before the
derivation. Near misses cover a field reset from another field, a field
reset by rebinding its variable, a field derived from another variable's
field, immediately called, parenthesized, deferred and `go` literals, also
inside loops, a package-level literal, literals passed to
`(*sync.Once).Do`, `sync.OnceFunc` and `Cleanup` on `*testing.T` and
`testing.TB` inside a loop, a reset inside a literal, and a literal deriving
its own variable.

A read-only run over the external application codebase and the reusable
`go-*` modules found no field or function literal that grows a context;
the two loop findings in go-fault-injection remain the only reports.

## Compatibility

`suspicious` is not in the default preset; the strict and pedantic profiles,
which enable it, now include the rule. No code in the external application
codebase is reported. It is a minor change.
