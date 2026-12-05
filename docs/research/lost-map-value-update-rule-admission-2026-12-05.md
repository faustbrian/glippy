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
comma-ok form, when the variable is not read after that write. A write that
goes through a pointer, slice or map reaches shared memory and is not
reported. Test files are skipped.

## Near Misses

Each has a fixture: a value stored back into the map, a value returned, a
write into a slice field, a write through a pointer field, a map of pointers,
and a value read after the write.

## False-Positive Boundary

Any read after the write counts as a use, so a copy that is only logged
after the change is not reported. A write inside a loop whose variable is
read earlier in the loop body on the next iteration is still reported.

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
