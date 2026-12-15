# Manual Append Loop Rule Admission, 2026-12-04

## Defect

A loop whose only work is appending each element of one slice to another
concatenates the two slices:

```go
for _, name := range extra {
	names = append(names, name)
}
```

`names = append(names, extra...)` says so directly and grows `names` at most
once. This is Staticcheck's S1011, ported as part of the Staticcheck
simplification group.

## Existing Coverage

The compiler and `go vet` accept the loop. gofmt's `-s` simplifications and
the modernize adapter do not rewrite it. Staticcheck S1011 reports it, and the
modules that run golangci-lint with Staticcheck already see it. Glippy users
without Staticcheck have no check, and no Glippy rule covered it.

## Contract

The rule reports the shapes Staticcheck S1011 reports, at the range of the
whole loop:

- `for _, v := range y { x = append(x, v) }`;
- `for i := range y { x = append(x, y[i]) }`; and
- `for i := range y { v := y[i]; x = append(x, v) }`.

`append` must be the builtin, called without `...`. `x` and `y` must have
identical types, `x` may not mention the loop variables or have side effects,
and in the two index forms `y` may not have side effects either, since it is
evaluated on every iteration. The loop may declare its variables or assign
existing ones.

## Near Misses

Each has a fixture: differing element types such as `[]int` into `[]any`,
appending to a different slice than the one assigned, appending an expression
of the value, a destination that mentions the value or the index, an index
loop over a call, a destination returned by a call, ranging over a map, a
blank value, two appends, a call instead of an append, a key and a value
together, a loop with no variables, an index form that appends the index or
another slice's element, a two-statement form that assigns an existing
variable, reads another slice, or uses the element in a call, three
statements, `append(x, v...)`, a method named like append, and a sliced
source such as `y[1:]`.

## False-Positive Boundary

Every report is a loop whose effect on `x` a single append reproduces, apart
from capacity, for any `y` that does not share a backing array with `x`
beyond `len(x)`. Calls count as side effects even when Staticcheck's purity
analysis proves the function pure, so a few index loops over pure calls are
not reported. Source operands are compared structurally for identifiers,
literals, field selections, index expressions and dereferences.

## Preset

The loop is correct code written the long way, so the rule joins the `style`
preset with the style and complexity categories, with the other Staticcheck
simplification ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the builtin and compare slice types. It
visits range statements, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The single append and the loop agree on the elements of the result except in
one case: when `y` shares a backing array with `x` and reaches past
`len(x)`, the loop's earlier appends overwrite elements of `y` that it reads
later, while the single append copies `y` as a block. The rule cannot prove
that the two slices do not overlap that way, so it offers no safe fix. The
capacity of the result may also differ, because the loop may grow the slice
several times; the language leaves the capacity append chooses unspecified,
so no correct program depends on it.

The suggestion `replace-append-loop` writes `x = append(x, y...)`. It needs
`--fix-suggestions`, and its help states the overlap condition. No fix is
offered when:

- the loop assigns existing variables with `=`, since they keep the last
  element or index after the loop and the rewrite would leave them unchanged;
- `x` is not a variable or a field reached from one without a pointer, since
  a map entry, slice element or pointer target would then be written, or
  dereferenced, even when `y` is empty, where the loop touches nothing;
- `y` calls a function or receives, since the single append may evaluate it
  before or after reading `x`;
- the loop has a label; or
- replacing the loop would discard a comment, through a `comments`
  withheld-fix record.

Fixture tests apply every suggestion and check that the result type-checks.
A behavior test runs a program before and after its suggestions, with
distinct slices, and compares the output.

## Staticcheck Parity

On Staticcheck's own S1011 testdata, run with Staticcheck v0.8.1 under Go
1.26, both tools report the same 4 loops on the same lines. The fixed copy of
that testdata builds and vets. The deliberate differences are the fix
conditions above, treating every call as a side effect, and the structural
comparison of operands.

## Frequency, Cost, And Dogfood

A read-only run of the three Staticcheck loop rules over 266 modules, 12 in
the external application codebase and 254 reusable `go-*` modules, loaded 201
modules with full type information; 65 were skipped because their packages
did not load, mostly for dependencies unavailable offline. This rule
reported one loop, in a `go-sso` test that appends each element of a
composite literal to a field. The report is correct; no fix is offered
because the literal's elements call functions. All 91 golangci-lint
configurations in those trees enable Staticcheck, which already reports
these loops, which likely explains most of the low count. The rule is
preventive for modules without Staticcheck.

Each visited loop does constant work apart from the operand comparisons,
which are linear in the operand size. The focused benchmark is
`BenchmarkManualAppendLoopPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
