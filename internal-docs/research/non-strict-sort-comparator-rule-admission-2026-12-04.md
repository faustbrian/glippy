# Non-Strict Sort Comparator Rule Admission, 2026-12-04

## Defect

A less function must be a strict weak ordering, so `less(a, a)` is false:

```go
sort.Slice(items, func(i, j int) bool { return items[i].rank <= items[j].rank })
```

With `<=`, equal elements are each less than the other. `sort.Slice` and
`sort.Sort` may then order them unpredictably, `sort.SliceStable` no longer
keeps equal elements in their original order, and `sort.SliceIsSorted` can
disagree with the sort. Rust's sort functions panic on such comparators since
Rust 1.81, which is the source of rank seven in the
[strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the comparator. Glippy's
`non-slice-sort` checks the first argument of `sort.Slice`, not the less
function. No Glippy rule checks it.

## Contract

The rule checks function literals passed directly to `sort.Slice`,
`sort.SliceStable`, and `sort.SliceIsSorted`, and `Less(int, int) bool`
methods of types that also have `Len` and `Swap` methods, including generic
types and promoted methods. It reports a `<=` or `>=` comparison, or a negated
`<` or `>`, whose one operand refers to the first index parameter and the other
to the second, or whose one operand refers to both and the other is the
constant 0, as in `strings.Compare(a, b) <= 0` or `x[i]-x[j] <= 0`, when it is a returned expression, the condition of an `if`
whose body is `return true`, or an operand of an `&&` or `||` chain in either,
outside nested calls and function literals. A non-strict tie-breaker, as in
`a.x < b.x || (a.x == b.x && a.y <= b.y)`, is reported too, because equal
elements still compare less. A local initialized from exactly one index
parameter and never reassigned, as in `a := items[i]`, counts as that
parameter.

Comparisons against a threshold, as in the partition comparator
`p[i] >= urgent && p[j] < urgent`, are a valid strict weak ordering and are
not reported. A comparison whose `&&` chain also compares the same operands
with `!=`, `<`, or `>` excludes equal elements and is not reported either,
including a negated leaf such as `!(a > b) && a != b`. A comparison after an
`if a == b` in the same block or case whose body ends in a return of
anything but `true` never sees equal operands and is not reported; a guard
that returns `true` makes equal elements less, so the comparison after it is
still reported. A three-way comparison is not matched against a `!=` of the
elements it compares, so `strings.Compare(a, b) <= 0 && a != b` is still
reported; that is a rare false positive.

## Near Misses

These do not report, and each has a fixture: strict comparisons; less
functions passed as values or built from helper calls; `<=` in a nested
function literal or a nested call; partition comparators against a
threshold; `a <= b && a != b` and `!(a > b) && a != b`; a `<=` after an
`if a == b` that returns, in a block or a switch case; a `<=` on a local that is reassigned; comparisons of one element with itself;
three-way `slices.SortFunc` comparators; `sort.Search` predicates, which are
not orderings; `Less` methods on types without `Len` and `Swap`, or with
another signature; and a `<=` stored in a variable before the return.
Positive fixtures also cover locals copied from elements, three-way
results of `strings.Compare`, `cmp.Compare`, `bytes.Compare`, a `Compare`
method, and a subtraction compared with 0, negated comparisons, `if` conditions returning
true, a `<=` after an `if a == b` guard that returns `true`, multi-line comparisons, parenthesized literals, an aliased `sort`
import, generic and pointer-receiver types, and promoted `Len` and `Swap`.

## False-Positive Boundary

A report is a less function that answers true when its two elements are
equal in the compared key. It is
harmless only when the sorted values are unique, which a reasoned suppression
can state; `<` gives the same result for unique values.

## Preset

The defect gives wrong or unstable order, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the `sort` functions and the method
signatures. It visits call expressions and function declarations, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Replacing `<=` with `<` is safe for unique values, but the
right tie-breaker is a program decision.

## Frequency, Cost, And Dogfood

The survey prototype found no instance. Running the implemented rule over
every module of the external application codebase's applications and the
reusable `go-*` modules reported nothing. The rule is preventive.

Each `sort` call or `Less` method costs one walk over the less function's
body. The focused benchmark is
`BenchmarkNonStrictSortComparatorPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
