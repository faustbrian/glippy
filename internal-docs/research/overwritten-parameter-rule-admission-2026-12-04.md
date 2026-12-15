# Overwritten Parameter Rule Admission, 2026-12-04

## Defect

A parameter that is assigned before the incoming argument is ever read
throws away whatever the caller passed:

```go
func scale(value int, factor int) int {
	factor = 2 // the caller's factor is never used
	return value * factor
}
```

Either the assignment was meant for another variable, or the parameter does
nothing and every caller passes a value with no effect. This is SA4009 from
DEVELOP-6521.

## Existing Coverage

`ineffective-assignment` reports assigned values that are never read, but
here the assigned value is read; it is the argument that is lost.
`constant-or-unread-parameter`, in the opt-in `restriction` preset, reports a
parameter the body never reads, but only for unexported functions that are
only called directly, and it is a refactoring rule. No Glippy rule cited
SA4009 before this one.

## Contract

For every function declaration and function literal with a body, the rule
reports a named parameter when:

- its SSA parameter value has no use, so no path reads the argument; and
- the body assigns to the parameter with `=` or `:=`.

The finding is on the parameter name, with the first assignment in source
order as related information. A read on any path, a compound assignment such
as `value += 1`, a branch join, a closure capture, or taking the address
keeps the argument alive in SSA, so none of them reports. This follows
Staticcheck's SA4009, which uses the same SSA referrer test, and its fixture
is the first positive case. In both tools a `_ = value` evaluation counts as
a use. Two differences remain. Glippy keeps debug references as uses, so
other discarded evaluations of the parameter, such as an identity
conversion, also count, while Staticcheck strips debug references after
lifting. Staticcheck's IR can also partly lift a parameter whose address
escapes after an earlier read, and then reports an overwrite before that
read, while x/tools SSA keeps any escaping parameter in memory, so Glippy
does not report it.

## Near Misses

These do not report, and each has a fixture: a parameter read before it is
reassigned, a compound assignment, a reassignment on one branch followed by a
read after the join, a parameter captured by a closure or whose address is
taken, an unused parameter that is never assigned, blank and unnamed
parameters, a shadowing declaration in an inner block or closure, and package
initializers, a parameter evaluated only by `_ =` before it is reassigned,
and a parameter reassigned on one branch and then only evaluated by `_ =`.
Staticcheck v0.8.1 reports none of these fixtures and reports exactly the
five positive ones.

## False-Positive Boundary

A report means the incoming argument is unreachable from every instruction
in the function, so the caller's value cannot influence it. It can still be
intended, for example a parameter kept only to satisfy an interface whose
value the implementation replaces; that case needs a reasoned suppression or
a renamed parameter.

## Preset

The defect is a lost argument or a wrong assignment target, and every report
is proven, so the rule joins the opt-in `suspicious` preset with the
correctness category, like the other Staticcheck counterparts. Promotion to
the default preset is a separate compatibility decision.

## Tier, Generated Files, Versions, And Suppressions

The rule needs SSA referrers. It runs once per function and literal, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions. It always asks for the debug form of SSA,
as Staticcheck builds it, so a discarded evaluation such as `_ = value`
counts as a use, as it does in Staticcheck, and the result does not depend on
which other rules run.

## Fix

No fix is offered; the right change may be another target variable or
removing the parameter.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found one report.
`(*CreationUnitOfWork).applyStatus` in `go-identity/postgres` takes a `now`
argument and replaces it with `w.DatabaseTime(ctx)` before reading it, so the
time its only caller passes is ignored. Whether the database time is the
intended source, which makes the parameter dead, or the caller's clock should
win, needs the owner's decision; it is recorded as a suspicion on
DEVELOP-6419. Ten golib modules did not load in that checkout because of
in-progress cross-module changes: `go-identity/oauth`,
`go-identity/reference`, `go-oauth-server` and its `device`, `oidc` and
`postgres` modules, `go-passkey`, and `go-scim` with its `organization` and
`postgres` modules. Those load failures are not caused by the rule.

Each unread parameter costs one walk of the function body, so the worst case
is the number of parameters times the body size.

## Compatibility

This is a new opt-in rule in the suspicious preset and changes no existing
rule.
