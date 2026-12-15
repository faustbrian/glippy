# Duplicate Subtest Name Rule Admission, 2026-12-12

## Defect

A table-driven test that names each subtest after a case field relies on
the names being distinct:

```go
tests := []struct {
	name string
	in   string
}{
	{name: "empty", in: ""},
	{name: "empty", in: " "}, // copied row, name not updated
}
for _, tt := range tests {
	t.Run(tt.name, func(t *testing.T) { check(t, tt.in) })
}
```

go test gives the second subtest the same name with a `#01` suffix. A
failure then no longer says which case failed, and `go test -run
'TestX/empty$'` selects one while `-run TestX/empty` selects both. This is
candidate 7 of the
[test-quality survey](test-quality-rules-survey-2026-12-07.md).

## Existing Coverage

The compiler, `go vet` and Staticcheck do not compare subtest names. No
Glippy rule does. jest's `no-identical-title` is the model.

## Contract

In a function in a `_test.go` file the rule reports a case of a table
when:

- a range with `:=` iterates a slice or array literal of struct cases, or
  pointers to them, directly or through a local variable bound to it with
  `:=` or `var` and used only as a range operand or with `len` and `cap`;
- a statement of the loop body itself calls `Run` from the testing package
  directly on a `*testing.T` or `*testing.B` variable, not through an
  embedding struct, declared outside the loop, passing a
  field of the case value unchanged as the name; the case value may first
  be copied with `tc := tc`;
- every statement before that call can neither leave the iteration
  (`continue`, `break`, `goto`, `return`, or a call to `panic`,
  `runtime.Goexit`, `os.Exit`, the log package's `Fatal` and `Panic`
  functions or the testing package's `Skip`, `Fatal` and `FailNow`, a
  call that is passed the test, which a helper may skip, a call of a
  local function value or of a function literal in place, all outside
  closures) nor change a case variable
  or the test the call runs on, also through a range clause with `=`: it uses the case only to read fields, never assigns to one,
  increments one, takes its address, calls a method on one, or uses it in
  a closure, and never assigns the test variable;
- the call's function argument uses the case only to read fields and
  makes none of those calls, outside the function literals it passes
  without calling them, since Go leaves the order of evaluating the name
  and that argument open;
- the function never assigns the test variable, also not in a closure a
  subtest may call, nor takes its address, the variable is not declared
  at package level, and
  the statements after the call can neither leave the loop (`break`,
  `goto`, `return`, outside closures) nor make a call that may stop the
  test as above, so every case reaches its call on the same parent;
- a table of pointers is ranged over by this loop only, since another
  loop could change a case through its pointer;
- the case sets that field to a non-empty string constant that, after go
  test's rewrite of spaces to underscores and of unprintable characters to
  escapes, equals the name of an earlier case.

Each later repetition is reported at its name, with the first case's name
as the related span, once even when several loops range over the same
table. The field is identified by its position, which is the same in the
case type and the table's element type even when the table variable
spells its type. Map tables cannot repeat a key and are not checked.

## Near Misses

Each has a fixture: distinct names, empty and omitted names, names built
with `fmt.Sprintf` or concatenation, a repeated value in a field other than
the one passed to `t.Run`, a `continue`, `t.Skip`, `panic`,
`runtime.Goexit`, `os.Exit` or `log.Fatal` before the call, a helper
passed the test or a local function value called before the call, a
name changed by a range clause, a name changed by a function literal
called in the `t.Run` arguments, a helper in the `t.Run` arguments that
is passed the test, a captured closure and a function literal called in
place that skip, a test variable reassigned after the call, a `break`,
`return` or `t.FailNow` after the call, the test's address passed to a helper
after the call or inside the subtest body, an alias of the test's
address, parenthesized or not, written after the call, a closure passed
to `t.Run` that reassigns the test, plainly or through parentheses, a
`Run` promoted from a struct that embeds the test, a package-level test variable, a table of
pointers renamed by an earlier loop, a case
shadowed by a new value, a case passed by address to the function
argument of `t.Run`, a test variable reassigned before the call, a call
inside an `if`, a nested `t.Run` inside a per-case parent, a parent declared inside
the loop, a name changed before the call by assignment, through `&tc`, by
a closure and through a copy, a method call on a case field, an increment,
a table changed by index, passed to a helper or reassigned, a range with
`=`, tables from a helper or a package variable, a `[]string` table, a
`Run` method of another type, a `Run` on a field selector, a name reached
through an embedded field, an element that is not a struct literal, a
key-only range, a map table, and a non-test file.

Positive fixtures cover keyed, positional and pointer elements, `&T{}`
elements, a `tc := tc` copy, a closure before the call that does not use
the case, a named constant equal to a literal, names equal after the space
rewrite, unprintable characters, a `var`-bound table read with `len`, a
table variable that spells its type, a table ranged over by two loops,
an array table with a `continue` and a closure after the call, and
`b.Run`.

A helper that stops the test without being passed it, such as a method
of a value that holds the test or a third-party logger's `Fatal`, is not
recognized, and neither is a subtest body that stops the parent test,
such as `t.SkipNow()` on the outer `t`; such a loop also stops every
later case, and go test reports the second as a failure, so the test is
already broken in another way.

## False-Positive Boundary

Each reported case runs `t.Run` with its constant name, because nothing
before the call can skip the iteration or change the name, and the table
the loop iterates is the literal the rule reads. Two cases with the same
rewritten name therefore run under that name and a numbered suffix. A
reported case is either a copied row whose name was not updated or a
redundant row; both are worth fixing.

## Preset

The rule joins `suspicious`: a repeated name is always ambiguous, but some
repeats are harmless redundant rows rather than missing coverage.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify the testing package's `Run`, the case
field and constant names. It walks each test function once to index
identifier uses, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Which case to rename, and to what, is a test decision.

## Frequency, Cost, And Dogfood

The survey's prototype found no repeated names. A read-only typed run over
248 Golib modules and the nine modules of the external application
codebase, apart from two applications under rework, reports 2 cases, both
in go-identity, and both real repeated names:

- the device-flow poll response test maps two errors to
  `temporarily_unavailable` and names both subtests after the code;
- the lifecycle mapping test lists `identity.account.link-token` twice,
  for two starting versions.

In both, a failure of one case cannot be told from the other by name.
Seven go-identity and go-passkey modules did not load because of
in-progress work and were not analyzed. The external application codebase
reports none.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
