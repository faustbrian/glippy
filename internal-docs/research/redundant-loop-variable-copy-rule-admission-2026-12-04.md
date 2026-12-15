# Redundant Loop Variable Copy Rule Admission, 2026-12-04

## Defect

A copy of a loop variable is redundant since Go 1.22:

```go
for _, exchange := range topology.Exchanges {
	exchange := exchange
	go apply(exchange)
}
```

Before Go 1.22 every iteration shared one loop variable, so the
[common mistakes page](https://go.dev/wiki/CommonMistakes#using-goroutines-on-loop-iterator-variables)
advised copying it before capturing it. Since
[Go 1.22](https://go.dev/doc/go1.22#language) each iteration declares its own
variables, so the copy only adds noise and suggests a hazard that no longer
exists. This is rank 8 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck's default set do not report it. The
`modernize` suite's `forvar` analyzer removes copies in range loops, but it
runs only in four applications. No Glippy rule covers it.

## Contract

Since 2026-12-07 the rule also reports copies later in the body; see the
section on them below.

The rule reports the first statement of a `for` or `range` body, at its
source range, when it is a short variable declaration `x := x` or
`a, b := a, b` whose every right-hand side is a variable that the loop
declares with `:=` and whose left-hand side reuses the same name, in a file
whose language version is Go 1.22 or later.

The copy is not reported when a later short variable declaration in the
body block reuses its name, as in `v, err := transform(v)`. With the copy,
that statement assigns to the copy, because the copy lives in the body block;
without it, the statement declares a new variable, because the loop variable
lives in the loop's own scope, so closures and pointers taken earlier would
see a different value, or the new variable could be unused.

In a three-clause `for` loop, the copy is reported only when the body never
assigns to it, increments it, takes its address, slices it, ranges into it,
or uses it as a selector base, and the condition and post statement never
take a loop variable's address, slice it, use it as a selector base, or
contain a function literal. The post statement runs on the next iteration's
variable, so writing to the loop variable itself, directly or through an
alias made in the header, would change what the loop or the next body sees.
In a range loop nothing reads the variable after the body, so apart from the
redeclaration case the copy is redundant.

## Near Misses

These do not report, and each has a fixture: a copy that a later
`v, err :=` in the body reuses, in range and three-clause loops, a
three-clause loop whose post statement takes the variable's address or calls
a function literal, a sliced array copy, a copy that is not the first
statement, a copy under a new name, a copy of a variable declared outside
the loop, a range loop that assigns with `=`, three-clause copies that are
incremented, assigned, address-taken, or used for a pointer-receiver method
call, a copy mixed with a new value, a loop with an empty body, and a file
whose `//go:build go1.21` constraint lowers its language version.

## False-Positive Boundary

Within the contract a report is a copy whose removal cannot change behavior.
The exclusions are conservative: a selector on a three-clause copy may be a
harmless field read, and a function literal in the post statement may not
touch the variable, but both are left alone. Copies inside closures are
not reported; copies later in the body are reported since 2026-12-07. A review round found the redeclaration,
header-alias, and array-slice cases that the first version missed.

## Preset

The rule joins the `style` preset with the style and complexity categories,
as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to match loop variables by identity and to read each
file's language version. It visits `for` and `range` statements, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

The safe fix `remove-loop-variable-copy` deletes the copy statement. It is
withheld when a comment starts inside the statement or on the line where it
ends, or ends on the line above it, such as `// capture the range variable`,
so deleting the statement would leave the comment behind.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported 3
application and 3 library production copies, as the survey estimated, plus 705
application and 877 library test copies. The production hits are range copies in
an application's legacy migration stores and in `go-rabbitmq-queues`'
`topology_apply.go`; sampled test hits are copies such as `path := path` and
`fixture := fixture` at the top of table loops. Every hit is a real redundant
copy. The survey's syntactic test count was higher, probably because it also
counted copies that are not the first statement of the body. Eight local library
checkouts had type errors from work in progress and were skipped.

Each loop costs a check of its first statement, plus one body walk for a
three-clause loop. The focused benchmark is
`BenchmarkRedundantLoopVariableCopyPackageAnalysis`.

## Compatibility

This is a new rule in the style preset and does not change the default
preset or any existing rule, so it is a minor change. The curated strict and
pedantic profiles, which enable `style`, now include it.

## Copies Later In The Body, 2026-12-07

DEVELOP-6747 closes the copyloopvar gap. copyloopvar v1.2.2 reports an
`x := x` copy of a loop variable in any statement of the loop body
itself, not only the first. The rule now does too: each statement of the
body is checked with the contract above, and every copy is reported, so
`topic := topic` followed by `usage := usage` gives two reports.

A copy after other statements needs one more condition, because those
statements see the loop variable itself. When one of them takes a loop
variable's address, slices it, uses a method value or calls a method on
it, which may take its address, or contains a function literal, an alias
could observe writes that the copy keeps apart:

```go
pointer := &item
item := item
*pointer = "changed" // with the copy, item keeps its value
```

Such a copy is not reported. Reading a field, as in `handle(current.name)`,
is a read by value and does not block the report. A copy after a labeled
statement is not reported either: a backward `goto` to that label runs the
copy again in the same iteration, where it copies the loop variable's
current value, so after a write to the copy the second pass would see the
written value once the copy is gone. The redeclaration
check now looks only at statements after the copy.

Deliberate differences from copyloopvar, which matches names without
types: a statement that also declares other names, such as
`item, extra := item, 1`, is still not reported, and copyloopvar's alias
mode is not offered.

The fixture in `redundant_loop_variable_copy_later_test.go` reports
copies after a call with a package selector, after a field read, after a
statement in a three-clause loop, and after an `if` statement, and leaves
alone copies after a closure, a method value, a slice expression, and a
label that a backward `goto` returns to, and before a redeclaration. The earlier near miss for a copy that is not the
first statement now uses an address taken before the copy.

A read-only run of all seven new and changed rules together, one module at a
time, over the Go modules of the external application codebase, apart from two
applications under rework, and all 256 golib modules reports 48 copies
later in the body, all in tests: 7 in golib and 41 in the private
applications, none in production code. Sampled reports are the second of
two copies in a row, such as `usage := usage` after `topic := topic`, or a
copy after a subtest name is computed from the loop variable. Every
report is a real redundant copy. Seven golib modules, six in go-identity and go-passkey, reported load errors
from in-progress work and were not fully analyzed.
