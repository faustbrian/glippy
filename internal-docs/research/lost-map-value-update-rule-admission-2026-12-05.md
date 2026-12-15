# Lost Map Value Update Rule Admission, 2026-12-05

## Defect

Indexing a map whose values are structs or arrays returns a copy, so

```go
order := orders[id]
order.Status = "sent"
```

changes only the copy. Unless `orders[id] = order` follows, the update is
lost. The candidate came from a comment on DEVELOP-6616.

## Sources

The Go specification on index expressions for maps and on assignability of
map elements, which is why `orders[id].Status = "sent"` does not compile and
code reaches for a copy instead.

## Existing Coverage

`ineffective-assignment` follows plain variables, not their fields, and
`ineffective-value-receiver-assignment` covers value receivers. `go vet` and
Staticcheck do not report this shape.

## Contract

Within one top-level function, the rule reports the first field or array
element write to a local variable declared with `:=` or `var` directly from
an index into a map whose element type is a struct or array, including the
comma-ok form, when the variable is not read after the statement holding
that write, so `value.Count = value.Count + 1` is reported. A write that
goes through a pointer, slice or map, including a field promoted through an
embedded pointer, reaches shared memory and is not reported. A variable
whose address is taken anywhere in the function, directly or through a
field or element such as `&value.Stats`, including by a pointer-receiver
method call, or that a function literal declared outside its scope captures,
as a deferred store-back does, is not reported. A copy declared and changed
inside one function literal, such as a handler, is followed there. Test files are skipped.

## Near Misses

Each has a fixture: a value stored back into the map, a value returned, a
write into a slice field, a write through a pointer field or an embedded
pointer, a map of pointers, a value read after the write, a deferred closure
that stores the value back, a value whose address is passed on, a value
given to a pointer-receiver method, a field whose address is passed on, and
a test file. A self-referencing update and a lost update inside a handler
closure are reported, and so are a loop that reads a different field of a
value declared outside it before writing another, and an accumulator that
reads the written field only inside its own write statement. A loop that
reads the written field before writing it, and a loop that passes the
whole value on before the write, are near misses.

## False-Positive Boundary

Any read after the write counts as a use, so a copy that is only logged
after the change is not reported. When a loop body holds the write but not
the variable's declaration, a read in that body, its condition or its post
statement counts, because the next iteration runs it after the write, when
it can observe the written path: a bare use of the variable, or a field or
element path that is a prefix or an extension of the written one, with any
index matching any other. A promoted field's path includes the embedded
fields it is reached through, so `v.Count` and `v.base.Count` match. A method
call may read any field of its receiver, so its path ends at the receiver:
`v.full()` observes every write to `v`, and `v.base.full()` every write under
`v.base`. A read inside the write's own statement does not count.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found one report, in `go-identity/status_test.go`. That
test changes a copy on purpose to show that a command does not share the
caller's value, so test files are now skipped, which leaves no reports. The
rule is preventive.

## Preset

The rule joins the `suspicious` preset: an update that can never reach the
map is a mistake outside tests.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for map element types and the path of the write. It
reads whole files, skips generated files, test files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Storing the value back and switching the map to pointer values are
different program decisions.
