# Manual Trim Rule Admission, 2026-12-04

## Defect

Checking for a prefix and then slicing it off by hand restates what
`strings.TrimPrefix` does, with room for off-by-one mistakes:

```go
if strings.HasPrefix(name, prefix) {
	name = name[len(prefix):]
}
```

`TrimPrefix` returns its argument unchanged when the prefix is absent, so
the statement is exactly `name = strings.TrimPrefix(name, prefix)`. The same
holds for `HasSuffix` with `s[:len(s)-len(suffix)]` and `TrimSuffix`, for
the `bytes` package, and for `strings.Contains` guarding `strings.Replace`.
This is Staticcheck's S1017.

## Existing Coverage

Staticcheck S1017 reports these shapes. gofmt's `-s` simplification does not
touch them. The modernize adapter's `stringscutprefix` analyzer reports a
`HasPrefix` or `HasSuffix` check whose first statement calls `TrimPrefix` or
`TrimSuffix` with the same arguments and suggests `CutPrefix` or
`CutSuffix`; it does not report the manual slicing forms. The nursery rule
`exact-suffix-as-cutset` reports `HasSuffix` guarding `TrimRight`. No Glippy
rule covered the slicing forms or the `Contains` and `Replace` form before
this one.

## Contract

The rule reports the condition of an if statement, at its source range,
when the statement has no init statement and no else branch, is not itself
an else branch, its condition is a call written as a selector on an
imported `strings` or `bytes` package with two arguments, and its body is
one `=` assignment of one value to the checked operand, where:

- for `HasPrefix(s, p)`, the value is `s[len(p):]`;
- for `HasSuffix(s, p)`, the value is `s[:len(s)-len(p)]` or
  `s[0:len(s)-len(p)]`;
- for the `strings` package, `len(p)` may be an integer literal equal to the
  length of a string literal `p`;
- for `Contains(s, old)`, the value is a `Replace(s, old, new, n)` call of
  the same package.

`len` must be the builtin. Operands match when they are the same variable or
constant, the same field selection or index expression of matching
operands, or equal literals, so no call is compared.

## Near Misses

These do not report, and each has a fixture, most adapted from Staticcheck's
S1017 test data: offsets that are unrelated constants or the wrong length,
`len` of the wrong value, wrong arithmetic in the suffix bound, a non-zero
low bound for a suffix, a high bound for a prefix, three-index slices,
assignments to another variable or from another value, `+=`, `:=`, two
assignments, extra statements in the body, an else branch, an init
statement, an else-if chain, a negated check, a shadowed `len`, calls as
operands, a multi-valued call as the check's arguments, `EqualFold`,
`ReplaceAll`, `Replace` of a different substring or value, and `bytes`
slicing with an integer literal offset. Positive fixtures without a fix
cover map elements, including a map whose type is a type parameter,
fields, slice elements, a package variable, a local captured by a deferred
function literal, a local whose address is taken, and a local whose method
is called.

The guarded `TrimPrefix`, `TrimSuffix` and `TrimRight` forms also do not
report. A dedicated test runs this rule with `modernize`,
`exact-suffix-as-cutset`, `inefficient-string-comparison` and
`index-for-contains` on one package and checks that each keeps its own
finding and that no two report the same statement.

## False-Positive Boundary

Every report is a statement with the same result as the unconditional call.
There are two deliberate differences from Staticcheck in reported
positives:

- Staticcheck also reports a `HasPrefix` or `HasSuffix` check guarding the
  matching `TrimPrefix` or `TrimSuffix` call. Glippy leaves that form to the
  modernize rule, so the two rules never give conflicting advice or
  overlapping fixes for one statement. The form is therefore reported only
  when `modernize` is enabled, which the curated strict and pedantic
  profiles do not do.
- Staticcheck compares operands syntactically, so it also matches operands
  such as `x[i+1]` or `(*r).name`. Glippy compares only variables,
  constants, field selections, index expressions of those, and literals,
  and does not report the rest.

## Preset

The form works but is longer and error-prone, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the packages, the builtin `len`, and
variable identity. It visits if statements, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe fix `use-unconditional-trim` replaces the whole if statement with
`target = pkg.TrimPrefix(s, p)` or `TrimSuffix`, built from the source of
the assignment target and the check's arguments with the package qualifier
as written, or, for the `Replace` form, with the body's assignment as
written. Every operand is free of calls, and the check had already
evaluated it, so the fixed statement evaluates the same values. The fixed
statement always assigns, where the original assigned only when the check
succeeded, so the fix is offered only when that extra write of an unchanged
value cannot be observed. The fix is not offered, and the diagnostic is
kept, when:

- the target is not a local variable or parameter: a map element, where
  the write would add the key or panic on a nil map, and a field, slice
  element or package variable, where the write could race with a
  concurrent reader;
- the target is a local that a function literal uses from outside, whose
  address is taken, or whose method is selected, since another goroutine
  may read it;
- the form is `bytes.Contains` guarding `bytes.Replace`, because
  `bytes.Replace` always returns a copy, so the slice would stop sharing its
  backing array when the check fails;
- the `Replace` replacement or count argument is not a constant, a variable
  or a package-level variable, because the unconditional call would
  evaluate it, and a field through a pointer could panic, when the check
  fails;
- any comment outside the kept assignment lies inside the statement, which
  makes the fix withheld for comments.

A scratch program covering every form, including a generic `~[]byte`
operand, a defined byte slice type, slice elements, fields through a
pointer and the literal offsets, printed the same output on a
grid of inputs before and after `glippy lint --fix`, and the fixed program
passed `go vet`.

## Frequency, Cost, And Dogfood

On Staticcheck's S1017 test data Glippy reports 12 of Staticcheck's 14
positives; the 2 it leaves out are the guarded `TrimPrefix` and
`TrimSuffix` forms that `stringscutprefix` reports. The read-only run over
the same 105 modules reported nothing; 103 modules loaded, and 2 did not
because their packages failed to load. The rule is preventive.

Each visited if statement does constant work; finding else-if branches walks
the file once and is memoized. The focused benchmark is
`BenchmarkManualTrimPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this rule does not
change default output or any existing rule. The curated strict and pedantic
profiles, which enable `style`, now include it. It is a minor change.
