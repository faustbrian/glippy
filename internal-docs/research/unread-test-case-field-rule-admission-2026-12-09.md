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

In a function in a `_test.go` file the rule reports a slice, array or
map literal whose elements or values are a struct type, or pointers to it,
when:

- the struct is anonymous, possibly through an alias, or named and
  declared in a `_test.go` file;
- a field of the struct, other than an embedded or blank field, is set by
  a keyed or positional element of the literal;
- every use of the table and its cases is one the rule follows, and none
  of them reads the field.

The rule follows a whitelist of uses and treats anything else as a place
where every field may be read:

- the literal is ranged over directly, or bound with `:=` or `var` to a
  single local variable of the function; a variable that is assigned the
  table later with `=` counts as escaping;
- that variable is ranged over with `:=` or without a value, indexed, or
  passed to `len` or `cap`;
- a case, the range value, an indexed element or a copy of either, has
  its fields selected, which reads them, or assigned, which does not; the
  selected field's value may then go anywhere;
- a case is copied with `:=`, `=` or `var` to another single local
  variable of the case type, whose uses are followed the same way; a
  closure's named result is not such a variable, since a bare `return`
  hands it on without naming it.

Uses inside closures, such as a `t.Run` body, count like any other. A field
used only to name a subtest is read. Passing a case or the table to a
helper, calling a method on a case, taking its address, comparing,
converting or storing it, or ranging with `=` all count as escaping, so the
table is not reported. Tables declared at package level or returned by a
helper are not checked.

An earlier design tracked where case values could leave the package and
reported fields that no selector in the package read. Two review rounds
kept finding new ways out, through generic containers, exported names and
method calls, so the whitelist replaced it: it is sound by construction and
still reports the defect the survey found, a `want` that is set and never
compared.

The finding is at the first key or positional value that sets the field.

## Near Misses

Each has a fixture: a case passed to a helper, a method called on a case,
a case's address taken, a case passed to `fmt.Sprint`, the table passed to
a function, appended to, sliced, used as a map key or as a range target,
an indexed element passed to a function, a range with `=`, a case copied
to an `any` variable, to two variables at once, to a struct field, to a
package variable, to a closure's named result handed on by a bare `return`
or set by a deferred assignment, or to a copy that is then wrapped in
parentheses, a table bound together with another value, a package variable
reassigned to a table, a table passed directly to a function, tables at
package level or returned by a helper, an embedded and a blank field, a
field the table never sets, a struct declared in a non-test file, and
literals that are not case tables.

Positive fixtures cover an anonymous slice table with an unread `want` and
an unread `assert func(*testing.T)` whose name field feeds `t.Run`, a
`var`-bound map table of a named struct, a positional array table of
pointers whose field is only assigned, a table of explicit pointers, and a
table read through an index, ranged with only a key, and copied through
`:=`, `var` and `=` before a field is read.

## False-Positive Boundary

The claim, that the test never reads the field, is exact for the uses the
whitelist allows, since each is visible in the function. Any other use
silences the rule for that table, so it misses tables whose cases go to a
helper; it never reports a field that code it cannot see may read. A
finding is either a missing check or dead data in the table; both are
worth fixing.

## Preset

The rule joins `suspicious`: a set but unread field is a missing check or
dead data in every case the contract covers.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for field identity and for the whitelist's type
checks. It walks each test function once to index identifier uses, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Whether to check the field or delete it is a test
decision.

## Frequency, Cost, And Dogfood

The survey's name-based prototype found 3 hits in Golib and 2 in the
external application codebase. A read-only typed run over 249 Golib
modules, glippy included, and the ten modules of the external application
codebase reports 5 fields; seven Golib modules did not load because of
unresolved local dependencies.

The first typed design, which tracked where case values could leave the
package, reported 15, and 8 were false positives: commands returned by a
planner function passed to a generic process manager in
go-event-sourcing, and fixtures marshaled to JSON inside a manifest struct
in go-library-tools. The whitelist reports none of those.

Of the 4 Golib reports:

- 1 is a real defect: go-rate-limit's postgres edge test sets an expected
  error per case and only checks that an error occurred, so a wrong error
  passes. It is filed as DEVELOP-7026.
- 3 are dead data: an `instance` field in go-json-schema that the per-case
  closure never needs, and a `name` field in the semver tests of go-queue
  and go-wire that no subtest uses.

The private report is a real defect: a `want` outcome that is set for every
row and never compared, while the assertion below the loop checks
hard-coded indexes and misses one row's outcome. The earlier design also
reported a `reason` field that documents known differences in a
package-level table; the whitelist does not check package-level tables.
The survey's second private defect, a per-case `assert func(*testing.T)`,
is declared but never set in the table, so the rule does not report it; it
is an unused field rather than an unread expectation.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
