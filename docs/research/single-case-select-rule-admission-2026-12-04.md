# Single Case Select Rule Admission, 2026-12-04

## Defect

A select statement with one communication case and no default is a plain
send or receive written with an extra level of nesting:

```go
select {
case value := <-results:
	process(value)
}
```

The select blocks until the one operation can proceed, exactly like
`value := <-results`, so the statement suggests competing cases that do not
exist. The same shape inside a conditionless loop is often a hand-written
range loop:

```go
for {
	select {
	case job := <-jobs:
		run(job)
	}
}
```

## Existing Coverage

This is Staticcheck S1000. The compiler and `go vet` accept the statement,
and neither gofmt's `-s` simplifications nor the modernize adapter cover it.
golangci-lint's staticcheck linter, which includes the S checks, runs in the
application monorepo's checkout, document, forex, identity, rate and ship
applications and in one infrastructure module. The other applications, the
reusable modules and Glippy users have no such check, and no Glippy rule
covers it.

## Contract

The rule visits statement lists, which are blocks, switch case bodies and
select case bodies, and reports a select statement, at its `select` keyword,
when the select has exactly one clause and that clause sends or receives.

It reports a conditionless for loop, at its `for` keyword, instead of its
select when the loop has no init, condition or post statement, its body is
exactly one such select, the clause receives and discards the value or
assigns or declares exactly one variable, and the channel expression
contains no call and no receive. The select inside a reported loop is not
reported again.

A select whose only case receives from `time.After` and discards the value
is left to `elaborate-sleep`. Staticcheck reports that statement under both
S1000 and S1037; leaving it to one rule means the two rules never report or
fix the same statement.

## Near Misses

These do not report, and each has a fixture: an empty select, a select with
only a default, a select with one case and a default, a select with two
cases, and a switch with one case. The time.After shape is not reported by
this rule, while an assigned `at := <-time.After(d)` and a receive from
`time.Tick(d)` are.

For loops that are not range candidates have their select reported instead,
each with a fixture: a loop with a condition, a loop with another statement
beside the select, a two-value receive, a channel expression that calls a
function or receives from another channel, and a send. A loop over a select
with two cases and a loop with a plain receive report nothing.

## False-Positive Boundary

Every report is a statement whose single-case select can be written as the
plain operation with the same blocking and panics. The evaluation order is
the same too, except for a receive assigned to an index, field or
dereference, whose operands a select evaluates after the receive and a
plain assignment evaluates before it; the fix is not offered there. The
for range report is advice without a fix: the range loop stops when the
channel is closed, where the select loop keeps receiving zero values, and an
unlabeled break in the case then leaves the loop instead of the select.
Range candidates are therefore limited to channel expressions the loop could
evaluate once and to receives that range can express.

Staticcheck also reports a select with only a default clause, a two-value
receive loop as a range candidate, which `for v, ok := range ch` cannot
express, and loops whose channel expression is evaluated again on every
iteration. This rule does not; the known limitations list each difference.
On Staticcheck's own S1000 and S1037 test files and an extended probe file,
every other report matches Staticcheck's position.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to check scopes for the fix and to recognize
`time.After`. It skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-plain-channel-operation` replaces the select with the
communication's source text followed by the case body, which keeps receive
assignments `v := <-ch`, `v, ok := <-ch` and `v = <-ch`, sends, and
parenthesized receives. The body text, including its comments, is copied
from the end of the case colon to the select's closing brace, and the
formatter re-indents it.

No fix is offered when:

- the select is labeled, since the label could be a break or goto target;
- an unlabeled break in the body, outside nested loops, switches, selects
  and function literals, leaves the select;
- a receive is assigned to anything other than identifiers, such as
  `m[key()] = <-ch`, since moving it would evaluate `key()` before the
  receive;
- a name the case declares already exists in the enclosing block, is
  declared by an earlier single-case select in the same block whose fix
  would move it there in the same run, or is used by a later statement to
  refer to an outer object it would then shadow;
- a name the case declares is a named result of the enclosing function,
  since a later bare return would then not compile;
- code follows the select's closing brace on the same line, which a line
  comment at the end of the case body would hide;
- the case declares names and a labeled statement follows in the block,
  since a goto could then jump over the moved declaration; or
- the body contains another single-case select, so the edits could
  overlap. Once the inner select is fixed, the next run fixes the outer one.

The fix is withheld when a comment outside the communication and the case
body, such as one after `select {` or between `case` and the operation,
would be lost. Fix tests apply every offered fix, format the result, check
the exact output, and type-check it again with nothing left to fix.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules under the private application
monorepo and the 139 reusable `go-*` modules reported nothing. 145 modules
loaded with full type information; 6 reusable modules were skipped because
their local checkouts did not type-check against their sibling modules. A
text search found single-case-looking selects only with a default clause,
which the rule correctly ignores. Part of the zero is existing enforcement,
since Staticcheck runs in seven of the monorepo modules. The rule is
preventive.

Each visited statement list does work proportional to its statements, and
the set of range-loop selects is built once per file. The focused benchmark
is `BenchmarkSingleCaseSelectPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
