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
limit kept in an enum's group, hides among the counted constants. The rule
is adapted from golangci-lint's iotamixing check, one of the sound checks
DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at how a const group
mixes iota with explicit values. `persisted-iota-enum` reports iota enums
whose values are stored, a different defect.

## Contract

The rule is adapted from iotamixing. In a const group in which some
constant's value uses the predeclared iota anywhere in its expression,
resolved through types so a local constant named iota does not count, it
reports each constant whose value does not use iota, at its name, so a
specification that names several constants is checked value by value.
The message says when the next specification has no value, so the
constants after it repeat the explicit value instead of counting, and
when the constant comes before the first counted one, so iota counts it
and the counted constants are shifted by one per constant before them.

A value built only from other constants of the same group, with
operators, conversions and literals, such as a mask of counted flags, an
alias of a counted value or a count sentinel such as `NumKinds = KindC +
1`, belongs to the sequence and is not reported, unless the next
specification has no value and so repeats it, or it comes before the
first counted constant and so shifts the count, as in `Default = KindB`
ahead of `KindA Kind = iota`. A value that also names a constant outside
the group, a function or a builtin is reported.

Unlike iotamixing, which counts only a bare `iota` value and reports once
per group by default, the rule accepts expressions such as `1 << iota`
as counting, reports each constant, and exempts values derived from the
group.

## Near Misses

Each has a fixture: a single `const x = iota`, a group without iota, a
group where every value uses iota, including `iota + 1` and `iota * 2`, a
group inside a function whose iota is a local constant, a `var` group, a
parenthesized `type` group, an alias of a counted constant in the same
specification as the first counted one, and a flag group closed by a mask of its
flags, a conversion of one of its constants and a count sentinel.

Positive fixtures cover an explicit value followed by a constant that
repeats it, a typed explicit value, a value before the first iota, a
specification with two fixed names, a string constant after shifted iota
values, a value mixing a member with an outside constant, one using
`len`, a mask of the group's flags followed by a constant that repeats
it, a two-name specification mixing iota with a fixed value followed
by a specification that repeats it, a derived alias before the first
counted constant, and a single declaration `const A, B = iota, 5`.

## False-Positive Boundary

The claim is exact: a reported constant has an explicit value that does
not count in a group that does. Whether the mix is a defect depends on
whether a constant after it repeats the value or the counted constants
shift, which the message states.

## False-Negative Boundary

A value that names a constant of the group and adds a literal, such as
`FlagA + 100`, counts as derived and is not reported unless a constant
after it repeats it. A single declaration of several names, such as
`const A, B = iota, 5`, is checked like a group, so `B` is reported.

## Preset

DEVELOP-6751 and the gap analysis place the rule in `suspicious`, for the
repeated value and the shifted count it names, both counting defects.
The run below observed neither: its two reports are unrelated size limits
kept in an enum's group, a mix that no defect followed yet. The rule
stays in `suspicious` because its reports are rare and each names a group
that the next added constant can break.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve iota and the group's constants. It reads
each const declaration once, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether a constant belongs in its own block or should
count is a design decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
reports 2 constants, both in go-router: two size limits declared in the
group of an iota parameter-kind enum. Neither repeats into a following
constant. Before values built from the group's own constants were exempt,
the run also reported a flag mask in go-kafka and go-openapi and two
aliases of counted modes in go-openapi. Seven go-identity and go-passkey
modules did not load because of in-progress work and were not analyzed.

## sqlclosecheck

sqlclosecheck, the other check of this batch, needs no new rule. A
fixture in the `resource-not-closed` tests, with `db.QueryContext` rows
iterated and scanned without `Close` and a `db.PrepareContext` statement
executed without `Close`, gets a report for each, and rows closed with
`defer` get none, because `*sql.Rows` and `*sql.Stmt` have a
conventional `Close` method, `Next` and `Scan` do not discharge it, and
that rule follows every path to a return. The policy-rule overlap notes
that named golangci-lint sqlclosecheck as authoritative for database/sql
now name `resource-not-closed`. pgx query results belong to
`pgx-rows-not-closed`.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
