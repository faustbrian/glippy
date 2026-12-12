# Iota Mixed Const Group Rule Admission, 2026-12-12

## Defect

A const group that counts with iota reads as a sequence. A constant in it
with an explicit value that does not use iota breaks the sequence, and
every constant after it without a value repeats that explicit value
instead of counting:

```go
const (
	KindA Kind = iota
	KindB = 5
	KindC // 5, not 6
)
```

Even when nothing follows, an unrelated explicit value, such as a size
limit kept in an enum's group, hides among the counted constants. This is
golangci-lint's iotamixing check, one of the sound checks DEVELOP-6751
ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at how a const group
mixes iota with explicit values. `persisted-iota-enum` reports iota enums
whose values are stored, a different defect.

## Contract

In a parenthesized const group in which some constant's value uses the
predeclared iota, resolved through types so a local constant named iota
does not count, the rule reports each constant specification that has a
value which does not use iota, at its first name. When the next
specification has no value, the message says that the constants after it
repeat the explicit value instead of counting.

A value built only from other constants of the same group, with
conversions and operators, such as a mask of counted flags or an alias of
a counted value, belongs to the sequence and is not reported. A value
that also names a constant outside the group, a function or a builtin is
reported.

## Near Misses

Each has a fixture: a single `const x = iota`, a group without iota, a
group where every value uses iota, including `iota + 1` and `iota * 2`, a
group inside a function whose iota is a local constant, a `var` group,
a mask of the group's flags, and a conversion of one of its constants.

Positive fixtures cover an explicit value followed by a constant that
repeats it, a value before the first iota, a specification with two
names, a string constant after shifted iota values, a value mixing a
member with an outside constant, and one using `len`.

## False-Positive Boundary

The claim is exact: a reported constant has an explicit value that does
not count in a group that does. Whether the mix is a defect depends on
whether a constant after it repeats the value, which the message states.

## Preset

The rule joins `suspicious`, as the gap analysis proposed: its only
remaining reports are unrelated constants kept in an enum's group, and
the repeated value it names is a counting defect.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve iota and the group's constants. It reads
each const declaration once, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether a constant belongs in its own block or should
count is a design decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports 2 constants, both in go-router: two size limits declared in the
group of an iota parameter-kind enum. Neither repeats into a following
constant. Before values built from the group's own constants were exempt,
the run also reported a flag mask in go-kafka and go-openapi and two
aliases of counted modes in go-openapi. Seven go-identity and go-passkey
modules did not load because of in-progress work and were not analyzed.

## sqlclosecheck

sqlclosecheck, the other check of this batch, needs no new rule. A
fixture with `db.QueryContext` rows iterated without `Close` and a
`db.PrepareContext` statement executed without `Close` gets a
`resource-not-closed` report for each, because `*sql.Rows` and
`*sql.Stmt` have a conventional `Close` method and that rule follows
every path to a return.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
