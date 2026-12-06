# noctx, wrapcheck And errorlint Coverage, 2026-12-06

## Background

The DEVELOP-6381 consolidation mapped golangci-lint's errorlint, noctx and
wrapcheck to no Glippy rule, and the rule docs left contextless HTTP calls
and wrapping syntax to golangci-lint. The private application monorepo now
runs Glippy, so DEVELOP-6712 maps each upstream check to a Glippy rule and
adds the missing ones.

## Mapping

| Upstream check | Glippy rule | Status |
| --- | --- | --- |
| errorlint comparison (`err == ErrX`, switch on err) | `sentinel-error-comparison` | existing |
| errorlint type assertion (`err.(*T)`, type switch on err) | `error-type-assertion` | existing |
| errorlint `fmt.Errorf` without `%w` | `unwrapped-error-format`, with `unwrapped-error-cause` for a cause kept as text | existing |
| noctx `http.Get`, `Head`, `Post`, `PostForm`, the `Client` methods and `http.NewRequest` | `call-without-context` | new |
| noctx `net.Dial`, `Listen`, `ListenPacket`, `Dialer.Dial`, the package lookups | `call-without-context` | new |
| noctx `tls.Dial`, `DialWithDialer`, `tls.Dialer.Dial`, `tls.Conn.Handshake` | `call-without-context` | new |
| noctx `exec.Command` | `call-without-context` | new |
| noctx `database/sql` methods | `database-call-without-context` and its `-variant` | existing |
| wrapcheck | `unwrapped-external-error` | new |
| nilerr | `swallowed-error` | DEVELOP-6712 part 1 |
| fatcontext | `context-grows-in-loop` | DEVELOP-6712 part 1 |
| forcetypeassert | `unchecked-type-assertion` | DEVELOP-6712 part 2 |

## call-without-context

The rule is modeled on noctx. Unlike noctx, it leaves `database/sql` to
`database-call-without-context` and skips test files unless `include-tests`
is set.

### Contract

The rule reports a call of a standard library function or method that has a
variant taking a context, from the list above, at the called function's
expression. The help names the variant.

### Near Misses

Each has a fixture: the context variants themselves, a local type with a
`Get` method, a method value that is not called, and a test file with
`include-tests` off.

### False-Positive Boundary

Every report runs without a context. In `main` before any context exists,
or in a constructor that builds a request only to parse a URL, nothing is
lost.

### Preset

The run found no defect, so the rule joins the opt-in `restriction` preset,
with the correctness category, and skips test files unless `include-tests`
is set.

## unwrapped-external-error

The rule is modeled on wrapcheck. Unlike wrapcheck, it does not report the
context errors, it finds a variable's source by its latest assignment before
the return rather than by its declaration, and it skips test files unless
`include-tests` is set.

### Contract

In a function or function literal whose last result is `error`, the rule
reports a `return` whose error result is a call to a function or method of
another package, or a variable whose latest assignment before the return,
by source position, was such a call. Calls named `Errorf`, `New`, `Unwrap`,
`Join`, `Wrap`, `Wrapf`, `WithMessage`, `WithMessagef` and `WithStack`, as in
wrapcheck's default ignore list, are not reported. Unlike wrapcheck, neither
are `ctx.Err()` and `context.Cause`: callers compare cancellation errors with
`errors.Is` rather than read them, and they were a quarter of the hits. Test
files are skipped unless `include-tests` is set.

### Near Misses

Each has a fixture: a wrapped error, a variable reassigned from a local call,
error constructors, `ctx.Err()` and `context.Cause`, a parameter, a function without an error result, a
return before the assignment, a call inside a nested function literal, a
bare return of named results, a field assignment, a local value, and a
conversion of nil.

### False-Positive Boundary

A report is an error that leaves the function exactly as another package
returned it. Many such returns are fine: a thin adapter whose caller adds
the context, or a driver error that already names the query. Same-module packages
count as other packages, as in wrapcheck.

### Preset

Wrapping every error is a policy choice, not a defect, so the rule joins the
opt-in `restriction` preset, with the maintainability category.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types to resolve callees. They skip generated files and
packages with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

No fix is offered. The context variants need a context the call site may not
have, and a wrapping message needs words only the author has.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo and the reusable
`go-*` modules, test files included, reported:

- `call-without-context`: 6 production and 507 test calls. In the monorepo,
  two load-testing commands listen in `main`, and a client constructor
  builds a request only to validate its URL. In golib, a test proxy and a release
  gate. None is a defect. The test calls are `http.Get` against `httptest`
  servers, which the default now skips.
- `unwrapped-external-error`: 9,867 production returns, 1,924 of them in
  the monorepo, and 1,687 in tests, after leaving out the 3,651 context
  errors; most return a database or codec error unchanged, which is the
  style the monorepo uses. The count confirms the rule is a policy for code
  bases that adopt wrapping, not a default.

go-identity and go-passkey failed to load in the local checkout, as in
earlier runs. Each rule does one walk per call or function. The focused
benchmarks are `BenchmarkCallWithoutContextPackageAnalysis` and
`BenchmarkUnwrappedExternalErrorPackageAnalysis`.

## Compatibility

Both rules are opt-in, so default output does not change. The policy rule
docs that pointed at golangci-lint noctx, errorlint and wrapcheck now name
these rules. It is a minor change.
