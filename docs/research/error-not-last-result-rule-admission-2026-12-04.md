# Error Not Last Result Rule Admission, 2026-12-04

## Convention

Go functions return their error last, so every call site reads
`value, err := f()`. A function that returns its error earlier breaks that
habit at each caller:

```go
func load() (error, *Config) // callers expect (*Config, error)
```

Staticcheck reports this as ST1008. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks result order, and `go vet` accepts it.

## Contract

The rule reports a function declaration or literal with two or more
results whose last result is not an error, unless its last two results are
an error and a bool, at the last earlier result whose type is `error`
(including through an alias): its name, or its type when unnamed.

## Near Misses

These do not report, and each has a fixture from Staticcheck's tests:
`(int, error)`, `(error, error)`, `(a int, b, c error)`, `(error, int, error)`,
the comma-ok forms `(error, bool)` and `(int, error, bool)`, single results,
results without an error, interface methods, and function types.

## Parity With Staticcheck

On Staticcheck's ST1008 fixtures the rule reports exactly Staticcheck's
positives. It also checks function declarations without a body, which are
implemented in assembly; Staticcheck checks only source functions with a
body.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `error` through aliases. It visits function declarations and literals. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

No fix is offered: reordering results changes every caller.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported one function: `(*Runner).handle` in `go-state-machine/runner/runner.go`
returns `(handlerErr error, panicked bool, attempted bool)`. It is a real
instance of the convention, not a defect, so it is not filed. Six `go-*` modules did not load because their local dependencies are out of
step (`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the
three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkStaticcheckStyleRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
