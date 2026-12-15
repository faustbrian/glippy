# Manual Slide Loop Rule Admission, 2026-12-04

## Defect

A counting loop that moves later elements of a slice to its start does what a
single `copy` does:

```go
for i := 0; i < n; i++ {
	bs[i] = bs[offset+i]
}
```

`copy(bs[:n], bs[offset:])` performs the same slide, and `copy` is defined
for overlapping operands, so it suits moving elements within one slice. This
is Staticcheck's S1018, ported as part of the Staticcheck simplification
group.

## Existing Coverage

The compiler and `go vet` accept the loop. gofmt's `-s` simplifications and
the modernize adapter do not rewrite it. Staticcheck S1018 reports it, and the
modules that run golangci-lint with Staticcheck already see it. Glippy users
without Staticcheck have no check, and no Glippy rule covered it.

## Contract

The rule reports the shape Staticcheck S1018 reports, at the range of the
whole loop: a counting loop whose first statement sets an index variable to
the integer literal `0`, possibly signed, whose condition is `i < n`, whose
increment is `i++`, and whose only statement is `bs[i] = bs[offset+i]`.
`bs`, `n` and `offset` must be identifiers, and `bs` must be a slice or a
type parameter whose types are all slices with one underlying type.

## Near Misses

Each has a fixture: a non-zero start, no first statement, a field as the
index, `<=`, a limit that is not an identifier, a limit or offset that is the
index itself, two statements, a destination not indexed by the index, fields
as the slice, a constant value, another slice as the source, `bs[i]`,
`bs[1+i]`, `bs[i+offset]`, an offset added to another variable, `offset-i`,
arrays, and a type parameter that admits both slices and arrays.

`bs[i+offset]`, other start values and other destinations are not reported,
as in Staticcheck. A limit or offset that is the index itself is not reported
because the loop does not slide anything; Staticcheck reports those with a
rewrite that refers to the index outside the loop.

## False-Positive Boundary

Every report is a loop that `copy` can replace when `0 <= offset`, `0 <= n`
and `offset+n <= len(bs)`. The rule does not prove those runtime facts, so it
decides how much to promise through the fix class instead of through the
report.

## Preset

The loop is correct code written the long way, so the rule joins the `style`
preset with the style and complexity categories, with the other Staticcheck
simplification ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell slices from arrays and to read type parameter
constraints. It visits for statements, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The loop and `copy` agree only when the bounds are valid. With bounds out of
range they fail differently: the loop panics once `offset+i` reaches
`len(bs)` and does nothing for a negative `n`, while `copy` stops at the end
of the shorter operand, panics on a negative `n`, and panics when `offset`
is negative or greater than `len(bs)` even if `n` is 0. The rule cannot
prove the bounds, so it offers no safe fix.

The suggestion `replace-slide-loop` writes `copy(bs[:n], bs[offset:])`. It
needs `--fix-suggestions`, and its help states the bounds to check. No fix is
offered when:

- the first statement assigns an existing index variable instead of
  declaring one, since the variable would keep its final value after the loop
  but not after the rewrite;
- `n` or `offset` is a negative constant, since the slice expressions would
  not compile;
- `copy` is shadowed;
- the loop has a label; or
- replacing the loop would discard a comment, through a `comments`
  withheld-fix record.

Fixture tests apply every suggestion and check that the result type-checks.
A behavior test runs a program before and after its suggestions, with valid
bounds, and compares the output.

## Staticcheck Parity

On Staticcheck's own S1018 testdata for Go 1.0 and Go 1.18, run with
Staticcheck v0.8.1 under Go 1.26, both tools report the same 2 loops on the
same lines. The fixed copy of that testdata builds and vets. The deliberate
differences are the fix conditions above and the skipped loops whose limit or
offset is the index.

## Frequency, Cost, And Dogfood

A read-only run of the three Staticcheck loop rules over 266 modules, 12 in
the external application codebase and 254 reusable `go-*` modules, loaded 201
modules with full type information; 65 were skipped because their packages
did not load, mostly for dependencies unavailable offline. This rule
reported nothing. All 91 golangci-lint configurations in those trees enable
Staticcheck, which already reports these loops, which likely explains most
of the low count. The rule is preventive for modules without Staticcheck.

Each visited loop does constant work. The focused benchmark is
`BenchmarkManualSlideLoopPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
