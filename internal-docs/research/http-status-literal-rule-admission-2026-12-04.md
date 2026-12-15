# HTTP Status Literal Rule Admission, 2026-12-04

## Convention

`http.Error(w, msg, 422)` makes readers look the number up;
`http.StatusUnprocessableEntity` names it.

Staticcheck reports this as ST1013. This is part of the
[Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue)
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

A read-only run over the external application codebase's Go modules, every
module under the local `go-*` checkouts, and Glippy itself reported
nothing. Six `go-*` modules did not load because their local dependencies
are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
The focused benchmark for this batch is
`BenchmarkStaticcheckStyleRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
preset or the `default` or `recommended` profiles, so it is a minor change.
The `strict` and `pedantic` profiles now include it.

## Response Status Sites, 2026-12-07

DEVELOP-6748 asked for the usestdlibvars v1.29.0 status checks that a
golangci-lint configuration runs and Glippy lacked. usestdlibvars reports
the same helper arguments as ST1013 and also these sites, which the rule
now reports too:

- the argument of `WriteHeader` called on a value whose method takes one
  `int` and whose type has a `Header` method returning `http.Header`, as
  every `http.ResponseWriter`, `httptest.ResponseRecorder` and wrapper
  does;
- the `StatusCode` value in an `http.Response` composite literal and the
  `Code` value in an `httptest.ResponseRecorder` one;
- either operand of `==` or `!=` whose other operand is
  `http.Response.StatusCode` or `httptest.ResponseRecorder.Code`;
- the case values of a `switch` on one of those fields.

usestdlibvars matches `WriteHeader`, `StatusCode`, `Code` and the package
names `http` and `httptest` by name. The rule resolves them with types, so
an aliased import still counts, while a `WriteHeader(columns int)` method
on an unrelated type, a struct of its own with a `StatusCode` field, and a
`WriteHeader` field of function type do not. Ordering comparisons such as
`StatusCode >= 300` are ranges, not codes, and stay unreported, as in
usestdlibvars.

usestdlibvars knows every status net/http names, including 103
`StatusEarlyHints`, 421 `StatusMisdirectedRequest` and 425
`StatusTooEarly`, which Staticcheck's ST1013 table lacks. The new sites use
the full table; the helper arguments keep Staticcheck's table, so ST1013
parity there is unchanged, and `http.Error(w, msg, 425)` stays unreported
while `w.WriteHeader(425)` is reported.

usestdlibvars has no allow-list and reports every code. The `allowed-codes`
option already covers that: an empty list reports every code, which a
fixture pins. The default stays Staticcheck's list.

At the new sites no call names net/http, so the fix qualifies the constant
with the name the file imports net/http under, adds the import when the
file lacks it, and is withheld when net/http is dot-imported or its name is
shadowed at the literal, as by a parameter named `http`. The message then
says `http.`. A `WriteHeader` method counts only when its type's `Header`
method takes no arguments and returns `http.Header`.

Positives with fixtures: `WriteHeader` on a `ResponseWriter`, on a struct
embedding one and on a recorder, the two composite literal fields, both
comparison orders, the recorder's `Code`, and switch cases on both fields.
Near misses with fixtures: the allowed codes, a variable, a code without a
constant, the unrelated methods and fields above, a `Header` method with
the wrong result, other `http.Response` and `http.Request` fields, an
ordering comparison, a tagless switch, and slice and map literals.

Compatibility: a project that enabled `http-status-literal` for ST1013
parity now also gets these usestdlibvars sites and codes, so the `strict`
and `pedantic` profiles report more; this is a minor change.

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
85 findings, all in test files and 72 of them in the applications: 27
`WriteHeader` arguments in test handlers, recorder `Code` comparisons, and
`http.Response` literals in transport fakes. All are correct. One golib
module did not load because of a type error in its tests.
