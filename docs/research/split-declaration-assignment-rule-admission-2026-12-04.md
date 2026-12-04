# Split Declaration Assignment Rule Admission, 2026-12-04

## Defect

A variable declared without a value and assigned on the next statement can
be declared with that value:

```go
var timeout time.Duration
timeout = defaultTimeout
```

`var timeout time.Duration = defaultTimeout` keeps the declared type and
states the initial value where the variable is introduced, so a reader does
not have to look past a zero value that is never used.

## Existing Coverage

This is Staticcheck S1021. The compiler and `go vet` accept the pair, gofmt's
`-s` simplification does not merge it, and the `modernize` adapter has no
analyzer for it. Glippy's `redundant-type-declaration` reviews declarations
that already have a value, and `ineffective-assignment` reports assigned
values that are never read; neither reports this pair.

## Contract

The rule reports a declaration statement together with the next statement
in the same block, from the start of the declaration to the end of the
assignment, when:

- the declaration is `var` with one specification that declares one variable
  with an explicit type and no value;
- the next statement is a plain `=` assignment of one value to that variable,
  named directly by its identifier;
- the value does not refer to the variable, including inside closures; and
- the block assigns the variable in no other assignment statement, including
  inside closures.

## Near Misses

These do not report, and each has a fixture from Staticcheck's set or
beyond: a value that refers to the variable, such as `append(z, "")` or a
recursive closure, a second assignment before or after the pair or inside a
closure, an unrelated assignment, a declaration of two variables or two
specifications, a compound assignment such as `+=`, a tuple assignment, a
parenthesized target, the blank identifier, constant and type declarations,
a declaration that is the last statement, and a pair in a switch case
clause.

## False-Positive Boundary

A report is a pair whose merge leaves the program unchanged. The value is
evaluated at the same point in both forms, it cannot observe the variable,
because the rule skips values that refer to it, and the variable's scope
starts after its declaration in both forms. The merged declaration keeps the
written type, so untyped constants and interface types convert the same
way.

## Related Rules

A fixture runs the rule with `ineffective-assignment` and
`redundant-type-declaration`. A declaration followed by two assignments keeps
its `ineffective-assignment` finding and is not reported by this rule. After
the fix, `redundant-type-declaration` reports `var merged int = value()`,
whose type the value already gives, and not `var boxed any = 3`, whose type
the value does not give; the two rules then lead to the shortest form.

## Staticcheck Parity

Every positive in Staticcheck v0.8.1's S1021 fixture reports in Glippy at
the same position, and none of its negatives does. Staticcheck's fixture
puts a comment on each reported line, so Glippy withholds the fix there; with
the comments removed the fixes apply and the source builds. Like
Staticcheck, the rule inspects block statements only, so switch and select
case clauses are not reported.

## Preset

The pair is longer than needed rather than wrong, so the rule joins the
`style` preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to match the variable's object across statements. It
visits block statements, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `merge-declaration-assignment` replaces both statements with
`var name Type = value`, using the written type and value text, so comments
inside them stay. The fix is withheld when a comment elsewhere between the
start of the declaration and the end of the assignment would be lost. When the
value is a closure whose body holds a reportable pair, both pairs are
reported but only the inner one has a fix, so the two fixes never overlap;
the outer pair gets its fix on the next run, as a fixture shows. If the inner
pair is suppressed or its fix is withheld, the outer pair stays reported
without a fix.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application monorepo
at `ae64a43e27` and the 93 local `go-*` and Glippy modules reported nothing.
The rule is preventive. Staticcheck v0.8.1 could not run on these modules
because they require Go 1.27.

Each block costs a walk of its statements, and a candidate pair costs a walk
of the block. The focused benchmark is
`BenchmarkSplitDeclarationAssignmentPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
