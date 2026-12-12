# Test Helper Shape Rule Admission, 2026-12-12

## Defect

golangci-lint's thelper asks a test helper to call `Helper` as its first
statement, so a failure in any statement names the caller's line, to
take its testing parameter first or right after a `context.Context`, and
to name it `t`, `b`, `f` or `tb` for `*testing.T`, `*testing.B`,
`*testing.F` and `testing.TB`. DEVELOP-7392 ports these checks, which
DEVELOP-6751 recorded as not ported.

## Existing Coverage

`missing-test-helper-call` reports a helper that fails the test without
ever calling `Helper`. No compiler, `go vet`, Staticcheck or Glippy
check looks at where `Helper` is called or at the testing parameter's
position or name.

## Contract

`test-helper-shape` checks the helpers `missing-test-helper-call`
considers: function and method declarations with a testing parameter
that are not test entry points or named subtest bodies. For the first
testing parameter it reports, under its own message key each and all on
the function name, a parameter that is neither the first parameter nor
the second after a `context.Context`, counting parameters rather than
fields, a named parameter whose name is not the one thelper expects, and
a parameter on which the helper, outside its function literals, calls
`Helper` but not as its first statement.

Differences from thelper: a helper that never calls `Helper` outside its
function literals is left to `missing-test-helper-call`, where thelper
reports any helper that does not start with `Helper`; only the first
testing parameter of any type is checked, where thelper checks the first
of each type; `Helper` must be called on that parameter, where thelper
accepts any testing value's `Helper`; only test entry points that go
test runs and named subtest bodies are skipped, where thelper skips
every name with a Test, Benchmark or Fuzz prefix; and grouped
parameters count one each, where thelper counts fields. As in thelper,
a pointer to a `context.Context` does not count as a context, unnamed
and blank parameters are checked only for position, and a variadic
testing parameter is not checked.

## Near Misses

Fixtures cover a helper that starts with `Helper`, a `testing.TB` and a
`*testing.F` parameter, a parameter after a `context.Context` and after
an alias of it, a helper that never calls `Helper`, a closure returned
by a helper whose own `Helper` call is first, a variadic and a blank
parameter, a second testing parameter, a named subtest body, a test
entry point and a function without a testing parameter. Positive
fixtures cover a late `Helper` in a branch, after a receive and after
another value's `Helper`, a method, parameters at the end, third after a
context, after two grouped contexts and after a pointer to a context, an
unnamed parameter, misnamed `*testing.T` and `testing.TB` parameters,
and one helper with all three problems, reported once per message key.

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
nine private application modules reports 580 findings on 580 helpers, 36
in the private monorepo: 547 `testing.TB` parameters named `t`, 27
`testing.TB` parameters with other names such as `testingContext`, five
`*testing.B` parameters not named `b`, and one misplaced parameter. No
helper calls `Helper` late; the one late call an earlier draft reported
was inside a returned closure, which the rule now treats as a helper of
its own. The earlier draft also split the misnamed parameters by whether
the name was lowercase, not by type, so its 552 and 22 are these 547,
27 and five plus the late call.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.