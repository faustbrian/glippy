# Elaborate Sleep Rule Admission, 2026-12-04

## Defect

A select statement whose only case receives from `time.After` and that has
no default only waits:

```go
select {
case <-time.After(backoff):
}
```

`time.Sleep(backoff)` says the same thing directly, without creating a timer
and a channel and without suggesting that other cases compete with the
timeout.

## Existing Coverage

This is Staticcheck S1037. The compiler and `go vet` accept the statement,
and neither gofmt's `-s` simplifications nor the modernize adapter cover it.
golangci-lint's staticcheck linter, which includes the S checks, runs in the
application monorepo's checkout, document, forex, identity, rate and ship
applications and in one infrastructure module. The other applications, the
reusable modules and Glippy users have no such check, and no Glippy rule
covers it.

## Contract

The rule visits statement lists, which are blocks, switch case bodies and
select case bodies, and reports a select statement, at its `select` keyword,
when the select has exactly one clause, that clause's communication is a
receive whose value is discarded, possibly parenthesized, and the received
channel is the result of calling the package function `time.After` with one
argument, through any import name, a dot import or a parenthesized
function. The case body may contain statements, as in Staticcheck.

Staticcheck also reports this statement under S1000. `single-case-select`
leaves it to this rule, so the two rules never report or fix the same
statement.

## Near Misses

These do not report, and each has a fixture: a time.After case beside
another case, a time.After case with a default, a case that assigns the
received time, a receive from `time.Tick`, a receive through a variable
holding `time.After`, a receive from a call returned by another call, a
package-local function named `After`, and a send.

## False-Positive Boundary

Every report is a select that can only wait for the duration to pass. The
argument is evaluated once on entry to the select, as it is in the
`time.Sleep` call, and a negative or zero duration returns at once in both
forms. On Staticcheck's own S1037 test file and an extended probe file, the
rule reports the same statements at the same positions, including a
parenthesized receive and a parenthesized call.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `time.After` and to check scopes for the
fix. It skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-time-sleep` replaces the select with a `Sleep` call on the
same package name as the `time.After` call, so an aliased import such as
`clock.After(d)` becomes `clock.Sleep(d)`; Staticcheck's fix always writes
`time.Sleep`, which does not compile under an alias. Under a dot import the
fix writes `Sleep(d)` only when `Sleep` names `time.Sleep` at the select. The
argument's source text is kept, and any case body follows the call; the
formatter re-indents it. Staticcheck offers a fix only for an empty body.

The fix has the same limits as `single-case-select`: no fix for a labeled
select, for a body with an unlabeled break that leaves the select, for case
body declarations that would clash with or shadow names in the enclosing
block or the function's named results, when code follows the select's
closing brace on the same line, or when the body contains another
single-case select. It is withheld when a comment outside the argument and the case body
would be lost. Fix tests apply every offered fix, format the result, check
the exact output, and type-check it again with nothing left to fix.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules under the private application
monorepo and the 139 reusable `go-*` modules reported nothing. 145 modules
loaded with full type information; 6 reusable modules were skipped because
their local checkouts did not type-check against their sibling modules. Part
of the zero is existing enforcement, since Staticcheck runs in seven of the
monorepo modules. The rule is preventive.

Each visited statement list does work proportional to its statements. The
focused benchmark is `BenchmarkElaborateSleepPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
