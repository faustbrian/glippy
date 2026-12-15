# Sort Wrapper Call Rule Admission, 2026-12-04

## Defect

Sorting a slice of ints, float64s or strings through its `sort.Interface`
wrapper says the same thing as the sort helper with more ceremony:

```go
sort.Sort(sort.StringSlice(names))
```

`sort.Strings(names)` sorts the same slice in the same order. The wrapper
form is a leftover from code written before the helpers were common, or
copied from code that sorts a custom type, and it makes readers check whether
a custom ordering is involved.

## Existing Coverage

Staticcheck S1032 reports this shape, inspected at
`honnef.co/go/tools@v0.8.1/simple/s1032`. The compiler and `go vet` accept
it, gofmt's `-s` simplification does not rewrite calls, and no Glippy rule
covered it. The `modernize` adapter does not cover it either: its
`slicessort` analyzer, from `golang.org/x/tools` v0.53.0, only rewrites
`sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })` to
`slices.Sort(s)`. It does not match `sort.Sort`, `sort.Ints`,
`sort.Float64s` or `sort.Strings`, so it neither reports the wrapper call nor
rewrites the helper call this rule's fix produces. The two rules' fixes
touch disjoint calls, so they cannot overlap in one run, and applying this
fix never creates a `modernize` finding. `non-slice-sort` and
`non-strict-sort-comparator` only inspect the `sort.Slice` family.

## Contract

The rule reports a call, at the range of the whole call, when:

- the callee is the package function `sort.Sort` with one argument, not a
  method expression such as `sort.IntSlice.Sort`;
- the argument is a conversion written as `q.IntSlice(x)`,
  `q.Float64Slice(x)` or `q.StringSlice(x)`, where `q` names the `sort`
  package; and
- the innermost function body that encloses the call, including any function
  literals nested in it, contains no other `sort.Sort` call whose argument is
  not such a conversion.

The last condition is Staticcheck's: a function that sorts both wrapper
conversions and other `sort.Interface` values keeps one consistent form.
Staticcheck judges every enclosing function body on its own and reports a
call when any of them qualifies. The innermost body is contained in every
outer one, so it qualifies whenever an outer one does, and checking it alone
gives the same result.

## Near Misses

Each has a fixture: a defined type with its own `Less`
(`sort.Sort(MyIntSlice(a))`), a value that already implements
`sort.Interface`, an interface value, a function that also sorts another
`sort.Interface` before, between or after the wrapper call or inside a nested
function literal, a conversion to `sort.Interface`,
`sort.Reverse(sort.IntSlice(a))`, `sort.Stable(sort.IntSlice(a))`, `sort.Sort`
called through a function value, a wrapper conversion through a dot import, a
parenthesized argument, and plain `sort.Ints` calls and unused conversions.
Positive fixtures cover every Staticcheck positive, including two calls in one
function, a call in a function literal, and a defined slice type converted to
`sort.IntSlice`, plus a type parameter constrained by `~[]string`, a renamed
`sort` import, a parenthesized callee, a multi-line argument, a value of type
`sort.IntSlice`, and a wrapper call in a function literal whose enclosing
function also sorts another `sort.Interface`.

## False-Positive Boundary

A report is a call whose replacement keeps the program's behavior. Since Go
1.22, `sort.Ints`, `sort.Float64s` and `sort.Strings` call `slices.Sort`,
which runs the same pattern-defeating quicksort as `sort.Sort`, generated from
the same template, with the same ordering, including NaN before every other
value. A randomized comparison of 20,000 slices mixing NaNs with different
payloads, negative and positive zero, and infinities produced bitwise
identical results from both forms. For ints and strings, equal elements are
indistinguishable anyway.

## Staticcheck Parity

On Staticcheck's S1032 testdata, `staticcheck -checks S1032` and this rule
report the same seven calls at the same positions, and the fixed file builds.
Both leave wrapper conversions through a dot import and parenthesized
arguments alone, and neither treats a method expression such as
`sort.IntSlice.Sort(x)` as a `sort.Sort` call, which a further fixture checks
against Staticcheck. The one deliberate difference is the fix: Staticcheck
offers none.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `sort.Sort` and the wrapper types through
renamed imports. It visits call expressions, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

The safe fix `use-sort-helper` replaces the whole call with
`q.Ints(x)`, `q.Float64s(x)` or `q.Strings(x)`, where `q` is the qualifier
through which `sort.Sort` was called and `x` is the conversion operand's
source text. The operand is evaluated once in both forms. Any value
convertible to one of the wrapper types has the wrapper's underlying slice
type, or is a type parameter whose type set has it, so it is assignable to
the helper's parameter and the fixed source compiles; a fixture applies every
fix, type-checks the result, and finds nothing left to report. If the
conversion used a second import name for `sort` that is now unused, the fix
coordinator removes that import. No fix is offered when `sort.Sort` is
called through a dot import, and the fix is withheld when a comment inside
the call but outside the operand would be lost.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase's modules and the
reusable `go-*` modules reported nothing in the 266 modules (12 in the
monorepo, 254 reusable); 201 loaded with full type information, and 65 were
skipped because their packages did not load, mostly through missing sibling
modules. A source search of all of them, skipped modules included, found no
instance of the shape either. The rule is preventive.

Each call node does constant work unless it is a `sort.Sort` call with a
wrapper conversion; then the rule walks the enclosing function body once. The
focused benchmark is `BenchmarkSortWrapperCallPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
