# Manual Copy Loop Rule Admission, 2026-12-04

## Defect

A loop that assigns every element of one slice or array to the same index of
another does what the `copy` builtin does:

```go
for i, v := range src {
	dst[i] = v
}
```

`copy(dst, src)` states the intent in one call, and for two arrays of the same
type a plain assignment `dst = src` does the same. This is Staticcheck's
S1001, ported as part of the Staticcheck simplification group.

## Existing Coverage

The compiler and `go vet` accept the loop. gofmt's `-s` simplifications and
the modernize adapter do not rewrite it. Staticcheck S1001 reports it, and the
modules that run golangci-lint with Staticcheck already see it. Glippy users
without Staticcheck have no check, and no Glippy rule covered it.

## Contract

The rule reports the shapes Staticcheck S1001 reports, at the range of the
whole loop:

- `for i, v := range src { dst[i] = v }`;
- `for i := range src { dst[i] = src[i] }`; and
- `for i := 0; i < len(src); i++ { dst[i] = src[i] }`, where `0` may carry a
  sign and `len` is the builtin.

The loop variables must be declared by the loop, the body must be that single
assignment, `dst` and `src` must not call, receive, take an address or mention
the loop variables, both must be slices, arrays or pointers to arrays, and
their element types must be identical. When both are arrays, or pointers to
arrays, of an identical array type, the rule suggests an assignment, unless
the destination is an array named by a plain identifier, where it suggests
`copy(dst[:], src[:])` for the reason given under Fix. Otherwise it suggests
`copy`, and then `copy` must resolve to the builtin.

## Near Misses

Each has a fixture: loops that assign existing variables, loops without a key,
bodies with more than one statement, destinations not indexed by the key,
values other than the range value, sources that differ from the ranged
operand, a sliced source such as `src[1:]`, counting loops with no init, a
non-zero or non-literal start, `<=`, a condition or increment on another
variable, `+= 1`, a limit that is not `len`, a method named like `len`, a
shadowed `len`, a source returned by a call, destinations that mention the key
or value, differing element types such as `[]any` and `[][4]byte`, map
destinations, string sources, and a shadowed `copy`.

## False-Positive Boundary

Every report is a loop that the builtin or an assignment can replace when
the destination is at least as long as the source, does not start inside it,
and can be evaluated without panicking. The rule does not prove those
runtime facts for slices, so it decides how much to promise through the fix
class instead of through the report.

Source operands are compared structurally for identifiers, literals, field
selections, index expressions and dereferences. Other forms, such as a sliced
source, are not reported, where Staticcheck compares any syntax.

## Preset

The loop is correct code written the long way, so the rule joins the `style`
preset with the style and complexity categories, with the other Staticcheck
simplification ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell slices, arrays and maps apart and to compare
element types. It visits range and for statements, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

`copy` and the loop agree only under conditions the loop does not state.
`copy` copies `min(len(dst), len(src))` elements where the loop panics once
`i` reaches `len(dst)`, and `copy` behaves as if the source were first
copied to a temporary buffer, where the loop reads elements it has already
overwritten when the destination starts inside the source. `copy` also
always evaluates the destination, where a loop over an empty source never
does, so a nil pointer or out-of-range index in the destination panics only
after the rewrite. Staticcheck offers its rewrite unconditionally; Glippy
splits it by what it can prove:

- The safe fix `replace-copy-loop` is offered only when both operands are
  arrays held in variables, or in fields reached from a variable without a
  pointer, and the destination array is at least as long as the source. Two
  such arrays are either the same storage or disjoint, the loop never runs
  past the destination, and evaluating either operand cannot fail. The fix
  writes `dst = src` for identical array types and `copy(dst[:], src[:])`
  otherwise. When the destination of an assignment is an array named by a
  plain identifier, it writes `copy(dst[:], src[:])` instead, because `dst =
  src` does not count as a use of a local variable, and a local array written
  only by the loop would no longer compile.
- The suggestion `replace-copy-loop-reviewed` is offered for slices, pointers
  to arrays and other array operands. It needs `--fix-suggestions`, and its
  help states the three conditions to check. A dereferenced source such as
  `*ap` is parenthesized before `[:]` is added.
- No fix is offered when the destination array is shorter than the source
  array, since that loop always panics and `copy` would hide it; when a source
  array is not addressable, such as an array read from a map, since `m[k][:]`
  does not compile; when an identifier destination needs `copy` and `copy` is
  shadowed; when the loop has a label, since the label would be left
  on the new statement; or, through a `comments` withheld-fix record, when
  replacing the loop would discard a comment.

Fixture tests apply the safe fixes alone and then every fix, and check that
the result type-checks. A behavior test runs a program before and after its
safe and suggested fixes, where the suggestion's conditions hold, and
compares the output.

## Staticcheck Parity

On Staticcheck's own S1001 testdata for Go 1.0 and Go 1.18, run with
Staticcheck v0.8.1 under Go 1.26, both tools report the same 36 loops on the
same lines. The fixed copy of that testdata builds and vets. The deliberate
differences are the fix classes above, the structural comparison of source
operands, and the copy message and fix, in place of Staticcheck's assignment,
for array destinations named by a plain identifier.

## Frequency, Cost, And Dogfood

A read-only run of the three Staticcheck loop rules over 266 modules, 12 in
the external application codebase and 254 reusable `go-*` modules, loaded 201
modules with full type information; 65 were skipped because their packages
did not load, mostly for dependencies unavailable offline. This rule
reported nothing. All 91 golangci-lint configurations in those trees enable
Staticcheck, which already reports these loops, which likely explains most
of the low count. The rule is preventive for modules without Staticcheck.

Each visited loop does constant work apart from the operand comparisons, which
are linear in the operand size. The focused benchmark is
`BenchmarkManualCopyLoopPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
