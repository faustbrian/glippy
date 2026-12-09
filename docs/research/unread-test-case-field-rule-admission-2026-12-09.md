# Unread Test Case Field Rule Admission, 2026-12-09

## Defect

A table-driven test lists its cases as struct values. When a field is set
in the table and never read, the test never checks it:

```go
tests := []struct {
	method Method
	want   string // set in every row, never compared
}{ ... }
for _, tt := range tests {
	if _, err := Format(tt.method); err != nil {
		t.Fatal(err)
	}
}
```

The reader sees an expected value and assumes it is compared, while the
test passes whatever `Format` returns. The same holds for a per-case
`assert func(*testing.T)` that is never called. This is candidate 3 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

`write-only-state` covers unexported struct fields and package variables,
not the fields of a case struct, and the compiler accepts unused fields.
No other Glippy rule, `go vet` or Staticcheck check reports it.

## Contract

In `_test.go` files the rule reports a slice, array or map literal whose
elements or values are a struct type, or pointers to it, when:

- the struct is anonymous, or named and declared in a `_test.go` file;
- a field of the struct, other than an embedded or blank field, is set by
  a keyed or positional element of the literal;
- no selector anywhere in the package reads the field, other than as the
  target of a plain assignment; and
- no value whose type can reach the struct, such as a pointer, slice,
  array, map or channel of it, a struct with a field of it, a function that
  takes or returns it, a tuple, or a generic type instantiated with it,
  goes anywhere other than to select a field or method, to index, to range
  with the same key and element types, to dereference or take its address,
  to assign or return it as the same type, to place it in a literal element
  or field of the same type, or to pass it to `len`, `cap`, `append`,
  `copy` or `delete` or to an in-package function or method expression
  whose parameter has the same type. A map key and an `==` comparison read
  every field, so they count as leaving; and
- no exported package-level name can reach the struct, since the external
  test package, which is analyzed on its own, may read it.

Reads and escapes are recorded under a generic type's origin, so a read
inside a method of `caseOf[T]` counts for `caseOf[int]`.

The finding is at the first key or positional value that sets the field.
Struct types are matched by identity, not by object, so a helper whose
parameter repeats an anonymous case struct reads the table's fields, and
a promoted field read through an embedding struct counts. A field used
only to name a subtest is read.

## Near Misses

Each has a fixture: a field read by a method of the case type, by a helper
that repeats the anonymous struct, through a method expression, by a
method of a generic case type, or only through promotion; a case passed to
`fmt.Sprint`, compared with `==`, used as a map index or a map literal
key, assigned to an `any` variable directly, through a multi-result call
or through `range`, placed in a positional struct literal or a
`map[string]any`, passed to a variadic helper, `println` or an `any`
parameter of a method expression, sent on a channel, returned by a closure
passed to `sync.OnceValue`, printed by a method of a generic case type,
held by a generic container passed to `fmt.Sprint`, held by a struct
passed to `json.Marshal`, or returned with an error to `t.Log`; an
exported case table read by the external test package; a range with `=`
over a pointer to an array; a composite literal of a type parameter; a
recursive case type; an embedded and a blank field; a field the table
never sets; a struct declared in a non-test file; and literals that are
not case tables.

Positive fixtures cover an anonymous slice table with an unread `want` and
an unread `assert func(*testing.T)`, a map table of a named struct passed
whole to a helper that reads only some fields, a positional array table of
pointers whose field is only assigned, a table of pointers returned from a
helper, a table returned with an error through two functions, and slice,
map and array tables ranged over with `=` into a variable of the case
type.

## False-Positive Boundary

The claim, that no code in the package reads the field, is exact once the
struct cannot leave the package's selectors. Code that receives a case
value otherwise, such as `cmp.Diff`, `reflect` or a generic helper, may
read every field, so the rule then stays silent. A finding is either a
missing check or dead data in the table; both are worth fixing.

## Preset

The rule joins `suspicious`: a set but unread field is a missing check or
dead data in every case the contract covers.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for field identity. It scans the package once,
memoized for every file, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether to check the field or delete it is a test
decision.

## Frequency, Cost, And Dogfood

The survey's name-based prototype found 3 hits in Golib and 2 in the
private application monorepo. A read-only typed run over 249 Golib
modules, glippy included, and the ten modules of the private application
monorepo reports 7 fields; seven Golib modules did not load because of
unresolved local dependencies.

The first typed run reported 15. Eight were false positives where the case
value left the package without being a direct argument: commands returned
by a planner function passed to a generic process manager in
go-event-sourcing, and fixtures marshaled to JSON inside a manifest struct
in go-library-tools. The rule now follows every type that can reach the
case struct, and each shape has a fixture.

Of the 4 Golib reports:

- 1 is a real defect: go-rate-limit's postgres edge test sets an expected
  error per case and only checks that an error occurred, so a wrong error
  passes. It is filed as DEVELOP-7026.
- 3 are dead data: an `instance` field in go-json-schema that the per-case
  closure never needs, and a `name` field in the semver tests of go-queue
  and go-wire that no subtest uses.

Of the 3 private reports, 1 is a real defect: a `want` outcome that is set
for every row and never compared, while the assertion below the loop
checks hard-coded indexes and misses one row's outcome. The other 2 are a
`reason` field that documents each known difference and is never read;
a comment would carry it without looking like an expectation. The
survey's second private defect, a per-case `assert func(*testing.T)`, is
declared but never set in the table, so the rule does not report it; it is
an unused field rather than an unread expectation.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
