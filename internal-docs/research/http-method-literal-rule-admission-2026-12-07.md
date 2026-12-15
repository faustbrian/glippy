# HTTP Method Literal Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the usestdlibvars v1.29.0 checks that a
golangci-lint configuration runs and Glippy lacks. This record covers its
`http-method` check and admits `http-method-literal` as a style rule.

## Existing Coverage

No rule checked HTTP method strings.

## Contract

The rule reports a string literal, optionally parenthesized, whose value is
exactly one of the nine methods net/http names (`GET`, `HEAD`, `POST`,
`PUT`, `PATCH`, `DELETE`, `CONNECT`, `OPTIONS`, `TRACE`) written:

- as the method argument of `http.NewRequest`,
  `http.NewRequestWithContext` or `httptest.NewRequest`;
- as the `Method` value of an `http.Request` composite literal;
- as either operand of `==` or `!=` whose other operand is
  `http.Request.Method`;
- as a case value of a `switch` on `http.Request.Method`.

These are usestdlibvars' sites. usestdlibvars matches names; the rule
resolves the functions and the field with types, so an aliased import
counts and a `Method` field of another type does not. usestdlibvars upper-
cases the literal before looking it up and so suggests `http.MethodGet` for
`"get"`. Methods are case-sensitive, so that rewrite would change the
request; the rule reports only exact matches. A named constant such as
`const verb = "GET"` is not a literal and is left alone, as in
usestdlibvars.

Positives with fixtures: every method, each call, a parenthesized
argument, a raw string, both composite literal forms, both comparison
orders, and switch cases. Near misses with fixtures: a lower-case method,
an unknown method, a constant, a variable, a concatenation, a URL argument
that happens to read `GET`, other `http.Request` fields, a local struct's
`Method` field, an ordering comparison, a switch on another type's field
and a constant case value.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
38 findings, all in test files and 18 of them in the applications: request
constructors and `http.Request` literals in tests, and method checks in
test handlers. All are correct. One golib module did not load because of a
type error in its tests.

## Presets

The rule joins the `style` preset with the style category, like
`http-status-literal`. The `strict` and `pedantic` profiles enable `style`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the field. It visits calls,
composite literals, binary expressions and switch statements. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

The safe fix `use-http-method-constant` replaces the string with the
constant, qualified with the name the file imports net/http under, and adds
the import when the file lacks it. It is withheld when net/http is
dot-imported or its name is shadowed at the literal.

## Compatibility

This is a new rule in the `style` preset. It does not change the `default`
or `recommended` profiles, so it is a minor change. The `strict` and
`pedantic` profiles now include it.
