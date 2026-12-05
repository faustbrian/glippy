# HTTP Status Literal Rule Admission, 2026-12-04

## Convention

`http.Error(w, msg, 422)` makes readers look the number up;
`http.StatusUnprocessableEntity` names it.

Staticcheck reports this as ST1013. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks status code arguments.

## Contract

The rule reports an integer literal, optionally behind a unary plus, passed
as the status code of
`http.Error`, `http.Redirect`, `http.StatusText`, or `http.RedirectHandler`
when net/http has a constant for it and its decimal value is not in the
`allowed-codes` option, which defaults to 200, 400, 404, and 500.

## Near Misses

These do not report, and each has a fixture: codes without a constant such
as 600, constants, the allowed 200, 400, 404, and 500, a multi-value call,
and other net/http functions.

## Parity With Staticcheck

On Staticcheck's ST1013 fixture the rule reports exactly Staticcheck's
positives. Like Staticcheck's `http_status_code_whitelist`, the
`allowed-codes` option takes decimal codes and defaults to Staticcheck's
list; a fixture pins a custom list. An entry that is not a decimal code
fails the run once the rule meets a literal status code.

## Preset

The rule joins the `style` preset with the style category, like the other
Staticcheck ST conventions. The `strict` and `pedantic` profiles enable
`style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the literal value. It visits call expressions. It skips generated files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

The safe fix `use-http-status-constant` replaces the number with the
constant, qualified the way the file imports net/http. A dot import gets no
fix.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local dependencies are out of
step (`go-identity/oauth`, `go-identity/reference`, `go-passkey`, and the
three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkStaticcheckStyleRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.
