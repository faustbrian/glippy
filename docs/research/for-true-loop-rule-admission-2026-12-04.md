# For True Loop Rule Admission, 2026-12-04

## Defect

A for statement whose only clause is the constant `true` spells an infinite
loop with a condition that never changes:

```go
for true {
	serve()
}
```

`for { ... }` already loops forever. The condition adds nothing and makes
readers check whether it can change. This is Staticcheck's S1006, part of
the S1 simplification port tracked in DEVELOP-6524.

## Existing Coverage

The compiler and `go vet` accept the loop. gofmt's `-s` simplification and
the modernize adapter do not rewrite it. Staticcheck S1006 reports it, and
Staticcheck runs through golangci-lint in the checkout, document, forex,
identity, postal, rate and ship applications. The other applications, the
reusable modules and Glippy users have no such check, and no Glippy rule
covers it.

## Contract

The rule reports a for statement, at the range from `for` to the end of the
condition, when:

- it has no init and no post statement; and
- its condition is an identifier that names a constant whose type is `bool`
  or untyped `bool` and whose value is true.

This is Staticcheck's condition. A package constant such as
`const forever = true` is reported like the predeclared `true`.

## Near Misses

These do not report, and each has a fixture: `for false`, a false package
constant, `for (true)`, constants of a named boolean type or of an alias of
`bool`, loops with an init statement, a post statement or both, a boolean
variable, a call, a local constant named `true` whose value is false, and
`for {}`.

## False-Positive Boundary

Every report is a loop whose condition is the constant true in the analyzed
build, so the loop always behaves as `for { ... }` there. A package constant
can differ under other build tags; the rule still reports it, as Staticcheck
does, but offers no fix for it.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style category, like the other S1 ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the constant. It visits for statements,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `remove-true-condition` replaces everything between `for` and
the opening brace with one space, so `for true {` and `for ; true; {` both
become `for {`. It is offered only when the condition is the predeclared
`true`, and it is withheld when a comment sits between `for` and the brace.

## Staticcheck Parity

Staticcheck's S1006 test data, plus fixtures for package constants, a named
boolean constant and a parenthesized condition, give the same reports from
both tools. One case differs by design: Staticcheck reports a loop in a
generated file whose `//line` directive points at a hand-written file, and
Glippy skips generated files entirely, as it does for every rule.

## Frequency, Cost, And Dogfood

A read-only run of the three S1 rules over the 261 modules under the private
application monorepo at `ae64a43e27` and the reusable `go-*` modules, with
packages that did not load skipped, reported no `for true` loop. The rule is
preventive; Staticcheck already enforces S1006 in seven of the applications.

Each visited loop does constant work. The focused benchmark is
`BenchmarkForTrueLoopPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
