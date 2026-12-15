# Single Case Table Rule Admission, 2026-12-12

## Defect

A table-driven test lists its cases and loops over them. A table with one
case adds the table and the loop without covering a second case:

```go
for _, tt := range []struct{ in, want string }{{"a", "A"}} {
	check(t, tt.in, tt.want)
}
```

Often the other cases were never written. This is candidate 8 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

No compiler, `go vet` or Staticcheck check counts table rows, and no
Glippy rule does.

## Contract

In a function in a `_test.go` file the rule reports a slice, array or map
literal whose elements or values are struct cases, or pointers to them,
when a loop over it runs over exactly one case: an array type of length
one, a map literal with one entry, or a slice literal with one element
that is not keyed or is keyed at index zero, since a keyed element at a
higher index leaves zero-value cases before it; and when a range loop with a value variable
iterates it directly or through a local variable bound to it with `:=` or
`var` and used only by range loops and `len` or `cap`. It finds tables as
`duplicate-subtest-name` does, sharing that rule's walker, but also
follows a table of pointers that several loops range over, since a loop
cannot change how many cases a table has. Each table is reported once, at
its type.

## Near Misses

Each has a fixture: a table with two cases, a table returned by a
function, directly and through a variable, an array of length two with
one element written, an array whose one element is keyed at index five, a
slice whose one element is keyed at index one, a one-element slice of strings, a table appended to, a table
passed to a helper, an empty table, a key-only range, a table that is
never ranged over, and a one-case table in a non-test file.

Positive fixtures cover a bound anonymous table ranged twice and read
with `len`, a direct table of pointers, a `var`-bound map table, and a
direct array table, a bound table of pointers ranged by two loops, and a
slice whose one element is keyed at index zero.

## False-Positive Boundary

A reported table has one case and the loop runs once, which is exact. A
one-case table is correct code and often grows later, so a finding is a
prompt to add cases or drop the table, not a defect.

## Preset

The rule joins `restriction`, as the survey proposed: every hit below is
correct and low value, none a defect.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the struct case check and for following the
table variable. It walks each test function once, skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Whether to add cases or drop the table is a test
decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
reports 6 tables: five in Golib (go-concurrency-limit, go-filesystem and
three in go-identity) and one in the external application codebase. All
are correct one-case tables. Seven go-identity and go-passkey modules did
not load because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `restriction` preset, which only exact rule
selection enables; it does not change any profile or existing rule, so it
is a minor change.
