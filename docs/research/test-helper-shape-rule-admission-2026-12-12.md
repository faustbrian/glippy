# Test Helper Shape Rule Admission, 2026-12-12

## Defect

golangci-lint's thelper asks a test helper to call `Helper` as its first
statement, so a failure in any statement names the caller's line, to take
its testing parameter first or right after a `context.Context`, and to
name it `t`, `b`, `f` or `tb` for `*testing.T`, `*testing.B`,
`*testing.F` and `testing.TB`. DEVELOP-7392 ports these checks, which
DEVELOP-6751 recorded as not ported.

## Existing Coverage

`missing-test-helper-call` reports a helper that fails the test without
ever calling `Helper`. No compiler, `go vet`, Staticcheck or Glippy check
looks at where `Helper` is called or at the testing parameter's position
or name.

## Contract

`test-helper-shape` checks the helpers `missing-test-helper-call`
considers: function and method declarations with a testing parameter
that are not test entry points or named subtest bodies. For the first
testing parameter it reports, under its own message key each, a
parameter that is neither first nor second after a `context.Context`, a
named parameter whose name is not the one thelper expects, and a
parameter on which the helper calls `Helper` but not as its first
statement.

Differences from thelper: a helper that never calls `Helper` is left to
`missing-test-helper-call`, which reports it when it fails the test;
unnamed and blank parameters are not checked for name or `Helper`; and
function literals are not checked.

## Near Misses

Fixtures cover a helper that starts with `Helper`, a `testing.TB` and a
`*testing.F` parameter, a parameter after a `context.Context`, a helper
that never calls `Helper`, a blank parameter, a second testing
parameter, a named subtest body, a test entry point and a function
without a testing parameter. Positive fixtures cover a late `Helper` in
a branch, after a receive and after another value's `Helper`, a method,
a parameter at the end, an unnamed parameter, and misnamed `*testing.T`
and `testing.TB` parameters.

## False-Positive And False-Negative Boundaries

The checks are exact for their definitions, but the naming check reports
a widespread, deliberate convention: most of the corpus names a
`testing.TB` parameter `t`. Only the first testing parameter is checked.

## Preset, Tier And Fix

The rule joins `restriction`. It needs types and package syntax, skips
generated files and packages with type errors, supports Go 1.25 and
later, honors ordinary suppressions, and offers no fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 581 helpers, 37 in the private
monorepo: 552 `testing.TB` parameters named `t`, 22 other names such as
`testingContext`, 5 `*testing.B` parameters not named `b`, one late
`Helper` call and one misplaced parameter.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
