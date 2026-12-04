# Invalid Template Rule Admission, 2026-12-04

## Defect

A template parsed from a constant string with a syntax error fails every
time the code runs:

```go
template.New("page").Parse("{{.Name}") // template: page:1: bad character U+007D '}'
```

Staticcheck reports this as SA1001. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule parses template constants; `go vet` does not either.

## Contract

The rule reports the constant argument of `Parse` called directly on the
result of `text/template.New` or `html/template.New`, when parsing it with a
fresh template fails with an error containing "unexpected" or
"bad character", the two syntax errors Staticcheck reports.

## Near Misses

These do not report, and each has a fixture: a template calling an
undefined function such as `{{fn}}`, which `Funcs` may add later; `Parse` on
a template held in a variable; `Parse` after `Delims` or `Funcs`; a method
value; non-constant text; and `Parse` methods of other types, including a
local type named `Template`.

## Parity With Staticcheck

On Staticcheck's SA1001 fixture the rule reports exactly Staticcheck's
positives. Other parse errors, such as `{{if}}` ("missing value for if"),
are not reported, matching Staticcheck's filter.

## Fix

No fix is offered. The intended value is a program decision.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The mistake is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the constant value. It visits
call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
The rule guards against a rare but certain mistake rather than an existing
backlog. Each call costs a callee lookup and, only for a constant argument,
one standard-library parse. The focused benchmark for the six constant
argument rules is `BenchmarkConstantArgumentRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
