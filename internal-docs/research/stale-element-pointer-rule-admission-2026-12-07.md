# Stale Element Pointer Rule Admission, 2026-12-07

## Candidate

The [strict rules survey](strict-rules-survey-2026-12-03.md) listed a
pointer into a slice kept across `append` (row B6) and left it
unprototyped because it needed SSA. The
[survey candidate decisions](survey-candidate-decisions-2026-12-07.md)
admit it to suspicious. This record admits it as `stale-element-pointer`.

## Existing Coverage

None. `shared-append-base` and `append-result-to-other-slice` report
appends whose result aliases another slice; neither follows a pointer to
an element across an append, and `go vet` has no such check.

## Contract

`p := &s[i]` points into the array behind `s`. When `s = append(s, v)`
runs out of capacity it copies the elements into a new array and `s`
refers to that array afterwards, while `p` still points into the old one.
A write through `p` after such an append is lost whenever the append
reallocated: `s` never sees it. A read through `p` still returns the
value the element had, so reads are not reported.

The rule runs on each function's control-flow graph. It starts at an
assignment or `var` declaration that gives a local variable `p` the
address of an element of a local slice variable `s`, or of a field
reached from the element with no pointer indirection, and follows every
path. An assignment `s = append(s, ...)` to the same variable marks the
pointer stale, and the first write through `p` after that is reported,
with the address and the append as labelled related spans. A write is an
assignment or increment of `*p`, or of a field or array element reached
from `*p` with no further pointer indirection. A path stops where `p` is
assigned, or where `s` is assigned by anything other than such an append
before it.

Positives with fixtures: an increment of the last element's field after
an append, a write through a field address, a `var` declaration with the
append in one branch, a loop body, a write inside a function literal
created after the append, an append after an `if`/`else` join, a nested
struct field, an array element, and a whole-element assignment. Near
misses with fixtures: reads through the pointer, a copy of the element,
writes through a pointer field, into a slice field and through a promoted
embedded field, passing the pointer to a function, a write before the
append, the pointer taken again after it, an append on a path that
returns, an append to another variable, `s` replaced before the append,
an array, a slice of pointers, a slice held in a field, an append that
reads through the pointer, an append-like helper call, and the pointer
reassigned by a `range` clause.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings, before and after the rule was narrowed from every use to
writes only; narrowing can only remove findings. One golib module did
not load because of a type error in its tests.

## Known Limitation

A slice made with `make` and enough capacity for every append before the
write is still reported, because the rule does not track capacity, though
such a write is not lost. Taking the pointer after the append, or keeping
an index, removes the dependence on capacity.

## Presets

A reported write is lost on every execution where the append
reallocated, and whether it does depends on the capacity at run time,
which the code does not control at that point. That is the soundly
preventive case the suspicious preset admits.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the control-flow tier. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. Taking the address after the append and keeping an index both
change the code's structure.

## Compatibility

The rule is a new opt-in suspicious rule. It changes no default profile,
so this is a minor change.
