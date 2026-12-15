# noctx, wrapcheck And errorlint Coverage, 2026-12-06

## Background

The DEVELOP-6381 consolidation mapped golangci-lint's errorlint, noctx and
wrapcheck to no Glippy rule, and the rule docs left contextless HTTP calls
and wrapping syntax to golangci-lint. The external application codebase now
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
| noctx `httptest.NewRequest` | `call-without-context` | new |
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
lost. A request from `http.NewRequest` that later gets a context through
`WithContext` or `Clone` is still reported.

### Preset

The run found no defect, so the rule joins the opt-in `restriction` preset,
with the correctness category, and skips test files unless `include-tests`
is set.

## unwrapped-external-error

The rule is modeled on wrapcheck. Unlike wrapcheck, it does not report the
context errors, it follows reaching definitions on the control-flow graph
rather than a variable's latest assignment, so an error a nil check has
already handled is never named, it skips returns after a deferred wrap, its
default ignore list adds a few well-known protocol error constructors, and
it skips test files unless `include-tests` is set.

### Contract

In a function or function literal whose last result is `error`, the rule
reports a `return` whose error result is a call to a function or method of
another package, a forwarded call such as `return strconv.Atoi(s)`, or a
variable, including a bare return of a named error, that a definition from
such a call reaches. Definitions are the assignments, declarations and
range `=` writes of the function's own error variables. Reaching
definitions are computed on the shared control-flow graph: a write
replaces a variable's definitions, the edge on which an `if`, `for` or
untagged `switch` condition proves the variable nil removes them (on the
false edge every `err != nil` disjunct of an `||` chain, as in
`err != nil || resp.StatusCode != 200`, and on the true edge every
`err == nil` conjunct of an `&&` chain, never a tagged switch's case), joins take the union, and calls that never return, such as
`os.Exit` and `log.Fatal`, end their paths. When several such definitions
reach a return, the first in the source is named. Not reported:

- calls named `Errorf`, `Wrap`, `Wrapf`, `WithMessage`, `WithMessagef` and
  `WithStack` in any package, and `errors.New`, `errors.Unwrap` and
  `errors.Join`, as in wrapcheck's default ignore list; a `New` of another
  package, such as a pool constructor, is reported;
- `ctx.Err()` and `context.Cause`: callers compare cancellation errors with
  `errors.Is` rather than read them, and they were a quarter of the first
  run's hits;
- calls listed in the `ignore-calls` option, each a full function name, a
  `path.Match` pattern over full names, or a package path. The default holds
  gRPC's `status.Error` and `status.Errorf`, connect's `NewError` and echo's
  `NewHTTPError`. A configured list replaces the default, so a code base
  lists its own error constructors together with the defaults it keeps;
- a return of a variable whose address is taken anywhere in the function,
  that a function literal assigns, or that a function literal captures from
  outside: a pointer, a closure or another call of the literal may write
  it, so it is not traced, and a parameter never written in the function
  has no definition;
- a return after a deferred call that rewrites the named error from itself,
  as in `err = fmt.Errorf("...: %w", err)`, or passes `&err`, as the
  deferred-wrap idiom does. A deferred `Close` stored into `err` or a
  recover turned into an error does not count.

The default `ignore-calls` list is replaced, not extended, by a configured
one.

Test files are skipped unless `include-tests` is set.

### Near Misses

Each has a fixture: a wrapped error, a variable reassigned from a local call,
error constructors, `ctx.Err()` and `context.Cause`, a parameter, a function
without an error result, a return before the assignment, a call inside a
nested function literal, a field assignment, a local value, a conversion of
nil, a deferred wrap through a closure or `&err`, a nil check that returns,
continues or panics before the return, also inside `case` and `select`
clauses and before a nested `if` that returns the variable, a comparison of
something other than a variable, an external call that a nil check handles
inside a branch while an internal error or a `var err error` declaration
reaches the return by the other path, a nil check combined with a status
check by `||`, a `err == nil && ok` branch that returns `err`, and `ignore-calls` entries given as a
full name, a package path and a method pattern. Reported cases include a
forwarded call, a bare return of a named error, a return before the
deferred wrap, a deferred `Close` into `err`, a recover turned into an
error, and a variable written by a call after its nil check: in an `if`
body, an `else`, an `if` init, a loop body, a `switch` case, and a `goto`
back to a label before the return, and two external calls in the two
branches of an `if`, where the first is named. A variable last written by a range with
`=`, or written in a closure such as a `sync.Once` callback, is a near miss:
it is not traced, and so is a retry closure that returns a captured error
after its nil check. A guard test checks every reported fixture
independently: on the control-flow graph, some assignment from the call
the message names must reach the return without a redefinition and
without crossing the edge of a nil check that proves the variable nil.

### False-Positive Boundary

A report is an error that leaves the function exactly as another package
returned it. Many such returns are fine: a thin adapter whose caller adds
the context, an error constructor of the code base's own that belongs in
`ignore-calls`, or a driver error that already names the query. Same-module
packages count as other packages, as in wrapcheck.

### Preset

Wrapping every error is a policy choice, not a defect, so the rule joins the
opt-in `restriction` preset, with the maintainability category.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types to resolve callees; `unwrapped-external-error` also
runs on the shared control-flow graph. They skip generated files and
packages with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

No fix is offered. The context variants need a context the call site may not
have, and a wrapping message needs words only the author has.

## Frequency, Cost, And Dogfood

A first read-only run over the external application codebase and the
reusable `go-*` modules, test files included, found 507 `http.Get` calls
against `httptest` servers and 2,269 unwrapped returns in tests, which is
why both rules now skip test files by default. A second run, with test
files skipped and the final contracts, reported:

- `call-without-context`: 7 production calls. In the monorepo, two
  load-testing commands listen in `main`, and a client constructor builds a
  request only to validate its URL. In golib, a test proxy, a release gate
  and an authentication test helper's `httptest.NewRequest`. None is a
  defect.
- `unwrapped-external-error`: 12,228 production returns, 2,866 of them in
  the monorepo, with reaching definitions; flattening `||` and `&&` chains
  in nil checks, added after that run, only removes reports. Most return a database or codec error unchanged, which is
  the style the monorepo uses; forwarded calls, bare returns and writes
  after a nil check, now reported, add more than the proven-nil and
  deferred-wrap skips remove. The
  count confirms the rule is a policy for code bases that adopt wrapping,
  not a default.

go-identity and go-passkey failed to load in the local checkout, as in
earlier runs. Each rule does one walk per call or function. The focused
benchmarks are `BenchmarkCallWithoutContextPackageAnalysis` and
`BenchmarkUnwrappedExternalErrorPackageAnalysis`.

## Compatibility

Both rules are opt-in, so default output does not change. The policy rule
docs that pointed at golangci-lint noctx, errorlint and wrapcheck now name
these rules. It is a minor change.
