# Unnamed Same Type Results Rule Admission, 2026-12-07

## Candidate

Row B44 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
which the [pedantic catalog audit](pedantic-catalog-audit-2026-08-13.md)
deferred for want of a complexity threshold. Repeated result types give a
threshold that needs no tuning: the signature cannot say which result is
which. This record admits `unnamed-same-type-results` as a restriction
rule.

```go
func bounds() (int, int)
```

[Code Review Comments](https://go.dev/wiki/CodeReviewComments#named-result-parameters)
recommends naming results when a function returns two or more values of
the same type, and gocritic's `unnamedResult` reports the same shape.

## Existing Coverage

None in Glippy, `go vet` or Staticcheck's default set.

## Contract

The rule visits every function signature, including interface methods,
function types and function literals. When the results are unnamed, it
groups them by identical type and reports each group of two or more once,
at the first result of the group, with the others as related locations
labelled "same type here". The message lists the results' positions.
Aliases count as the type they denote.

Positives with fixtures: `(int, int)`, three strings around an error,
two groups in one signature, an interface method, a function literal, and
an alias beside its type. Near misses: named results, distinct types, a
single result, and no results.

## Frequency And Classification

A capped, read-only run over the golib `go-*` modules and applications A–D
of the external application codebase reports 390 findings, 183 in golib and
207 in the applications, 112 of them in tests. The repeated types are
mostly `string` (107), `bool` (59), `int` (37) and `any` (25). A read
sample, such as `(int, int, bool, error)` from a parser and
`(string, bool, bool)` from a numeric-text helper, matches the contract:
the signature does not say which result is which. None is a false
positive, and none is a defect. One golib module did not load because of a
type error in its tests.

## Presets

Some pairs follow a well-known convention, such as the halves of a split,
and Go also has a convention against named results, so the rule is a
restriction rule.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to compare result types. It skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: the names are the author's choice.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
