# Swallowed Error Rule Admission, 2026-12-06

## Defect

A branch that has just found an error and then reports success loses the
failure:

```go
inner, err := decrypter.decrypt(ctx, encoded)
if err != nil {
	return nil, nil
}
```

The caller sees a nil error and an empty value, so a decryption failure, an
outage or a parse error reads as "nothing there". The mirror image,
`return err` in a branch where `err == nil` holds, returns success while it
reads as if it returned the error.

## Existing Coverage

The rule is modeled on golangci-lint's nilerr, which seven applications in
the external application codebase run (strict-rules survey, DEVELOP-6416,
rank 3). DEVELOP-6712 brings it into Glippy now that the monorepo runs
Glippy. No Glippy rule reports it:
`discarded-error` and `blank-error-discard` report an error that is never
read, and `nil-error-wrap` reports wrapping a nil error.

## Contract

In a function or function literal whose last result is `error`, the rule
finds `if` statements whose whole condition compares a variable of type
`error` with `nil`. In the branch where the variable is not nil, when the
branch never mentions the variable, every `return` of that function whose
error result is the `nil` literal is reported. In the branch where the
variable is nil, when the branch never assigns it or takes its address,
every `return` whose error result is that variable is reported, unless the
variable has its address taken or is assigned in a function literal anywhere
in the function. An `else if` counts as the other branch. Returns of nested
function literals belong to those literals. A return is reported once, for
the innermost branch that qualifies, so the report names that branch's
error.

## Differences From nilerr

nilerr works on SSA. This rule works on syntax and types, so the comparison
must be the whole `if` condition, any mention of the error in the branch
counts as handling it, and `switch` statements are not checked. Inside a
function literal, a closure or `&err` in the enclosing function is not seen. It also
skips the nil-branch check for an error a closure or a pointer may change.

## Near Misses

Each has a fixture: a branch that logs, compares or wraps the error, a
function without an error result, a compound condition such as
`err != nil && retry`, a comparison of something other than a variable, a
concrete error pointer type, a branch that reassigns the variable or takes
its address, a variable assigned in a closure or changed through a pointer, a return of a non-nil or other error, a conversion such as
`error(nil)`, a bare return of named results, and a return inside a nested
function literal.

## False-Positive Boundary

A report is always a branch that found an error and drops it without a
trace, which is what nilerr reports. Most such branches are deliberate:
a parse failure that becomes a false or invalid result, a denied outcome, or
a context that ended. Nothing in the code says which, so the rule cannot
tell them apart from a lost failure.

## Preset

Because most hits are deliberate, the rule joins the opt-in `restriction`
preset, for code bases that want each dropped error to carry a reasoned
suppression. It belongs to the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `error` variables and the `nil` literal.
It visits function declarations and literals, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions. Glippy does not honor `//nolint:nilerr`; the one such comment
found needs a `//glippy:ignore` instead.

## Fix

No fix is offered: whether to return the error or keep the result depends
on the caller's contract.

## Frequency, Cost, And Dogfood

A read-only run over the external application codebase and the reusable
`go-*` modules reported 47 production and 4 test findings. Of the 17 in
the monorepo, two looked like lost failures: a decryption helper that
returns nil when an inner value does not authenticate, the case the survey
found, and an adapter that returns an empty result when its upstream query
fails. Tracing both showed deliberate behavior that reproduces a legacy
system and that their tests pin, so neither is a defect. The rest convert
parse failures into invalid-field results, report denied or unavailable
outcomes, or end on a finished context. The golib findings follow the same deliberate patterns,
such as validators returning `false, nil` for unparsable input; one already
carries `//nolint:nilerr`. go-identity and go-passkey failed to load in the
local checkout, as in earlier runs.

The rule walks each function once and each qualifying branch once more. The
focused benchmark is `BenchmarkSwallowedErrorPackageAnalysis`.

## Control-Flow Version, 2026-12-07

DEVELOP-6743 moves the rule to the shared control-flow graph, as nilerr
follows SSA. A forward must-analysis records, per path, that an error
variable is non-nil and not yet mentioned, or that it is nil. The facts come
from the edges of `if`, `for` and untagged `switch` conditions: on the true
edge every conjunct of an `&&` chain holds, so `err != nil && retry` counts,
and, as in nilerr, only an explicit `else` edge counts on the false side,
where every disjunct of an `||` chain fails. A comparison yields no fact
when another operand of the same chain mentions the error, as in
`err != nil && errors.Is(err, sql.ErrNoRows)`: that condition handles it.
The case expressions of tagged switches compare with the tag, so they
yield none either. Any mention of a non-nil error
on the path after the check handles it, any write, declaration or range with `=` forgets
what is known, and joins keep only facts every incoming path agrees on.
Only the function's own variables are tracked, so a function literal no
longer sees captured errors, and the nil-branch report skips variables whose
address is taken or that a function literal assigns.

New fixtures cover conjunctions in either order, an `||` chain on an
explicit `else`, and a check whose branch joins again before the return,
and as near misses conjunctions and an `||` with `else` that examine the
error with `errors.Is` or `Error()`, a tagged switch whose case compares the
error with nil, and a nil branch whose error a closure's range may write.
The `err != nil && retry` near miss is now reported.

A read-only run over the external application codebase and the reusable
`go-*` modules, made before conditions that examine the error stopped
producing facts, a change that only removes reports, reported 55
production findings, 21 of them in the monorepo,
and 4 in tests. The eight new ones are conjunctions such as
`err != nil && rejectInvalid` that replace the error with a generated value,
a race lookup that returns the artifact another writer registered, and
retry loops that end on a finished context; all are deliberate, so the rule
stays opt-in.

## Compatibility

`restriction` is opt-in, so the new rule changes no default output. It is a
minor change.
