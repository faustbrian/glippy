# Discarded Error Rule Admission

Date: 2026-08-13

## Decision

Admit `discarded-error` to the opt-in `suspicious` preset at the types tier. It
reports call statements whose result tuple contains an error and excludes
formatted output, documented infallible writes, and test files by default.
`include-tests = true` opts test sources into the same contract.

## Evidence

- Clippy's `unused_must_use` and PHPStan's unused-result checks make ignored
  failure channels visible instead of relying on callers to notice them.
- Go permits a function or method call as a statement even when all return
  values, including errors, are discarded. The compiler and default `go vet`
  do not diagnose the general case.
- Focused fixtures cover single and multiple results, standard-library
  constructors, handled and explicitly blank-assigned errors, exact ranges,
  policy boundaries, and source versions.

Sources inspected on 2026-08-13 were Go 1.26.5's call-statement semantics and
default `unusedresult` vet catalog, Staticcheck source at
`d69e7ee19e2d79b721aa696626cea310c807dd3e`, and Clippy source at
`9a73ad846274efca140b1d2ea316b830fa1fb8de` including must-use result lints.
The default vet analyzer covers a configured function list, not general error
results.

## False-Positive Boundary

Best-effort operations can intentionally ignore failure. The rule is therefore
opt-in `suspicious`, and an intentional call needs an explicit handling choice
or reasoned suppression. It does not report explicit blank assignments,
formatted-output helpers, or test files unless configured. No fix is offered
because the correct propagation or recovery policy is contextual.

## Cost

Five package-analysis iterations on Apple M4 Max measured medians of
`43,791,650 ns/op`, `176,988 B/op`, and `1,198 allocs/op`. Package loading
dominates the single-rule fixture.

Initial Glippy dogfood exposed two deliberately ignored cleanup-close errors;
they were made explicit blank assignments. Initial prompts dogfood found only
fixture-driving test calls, which established the default test exclusion and
the explicit `include-tests` option. Final non-mutating dogfood completed
without findings over Glippy and `go-libraries/pkg/prompts` at
`6aa246ba6cd9e8bcb4d94d4ad156635285cc2f22`; the prompts repository head and
pre-existing dirty status were unchanged.

## Revisit Trigger

Revisit the infallible allowlist when standard-library APIs change or dogfood
identifies another documented always-nil result with material noise.

## Defer and Go Statements (2026-12-07)

errcheck reports a discarded error in a `defer` or `go` statement as well as
in a call statement (`errcheck/errcheck.go` at `kisielk/errcheck` v1.20.0
visits `*ast.ExprStmt`, `*ast.GoStmt` and `*ast.DeferStmt` alike). The rule
now does the same, controlled by `include-defer` and `include-go`, both on by
default.

Most teams run errcheck through golangci-lint with the `std-error-handling`
exclusion preset, which hides deferred `Close` calls and similar best-effort
cleanup. That preset is rule EXC0001 in
`pkg/result/processors/exclusion_presets.go` at golangci-lint v2.14.0
(<https://github.com/golangci/golangci-lint/blob/v2.14.0/pkg/result/processors/exclusion_presets.go>).
It matches errcheck's message text against one case-insensitive expression.
The rule's `exclude-calls` default is based on that list and tightened, so it
is not identical to it. It holds the same alternatives as separate patterns:
`(os\.)?std(out|err)\..*`, `.*Close`, `.*Flush`, `os\.Remove(All)?`,
`(.*\.)?[ef]?print(f|ln)?` and `os\.(Un)?Setenv`. Each pattern must match the
whole name, ignoring case, where the preset matches anywhere in the message.
The preset's `.*print(f|ln)?` also matches any name that merely ends in
"print", such as `Fingerprint`, so the default requires the last name segment
to be `print`, `printf` or `println`, optionally prefixed with `e` or `f`, as
in `Eprintln` or `Fprintf`.

As in errcheck, only a call of a declared function or method can be excluded.
Parentheses and explicit type arguments are stripped first, so
`closeutil.Close[*os.File](f)` is named `closeutil.Close`. The name is the
selector text when the operand is a chain of identifiers, such as
`resp.Body.Close`, and otherwise the function's full name, such as
`(example.com/pkg.closer).Close`. A call through a function value, such as a
func-typed field or package variable, and a call to an unqualified local
function are never excluded. The list is consulted only for a call that
returns an error.

`exclude-calls` applies only to calls in `defer` and `go` statements, so
bare call statements stay stricter than golangci-lint's preset. In
golangci-lint the preset also hides bare `c.Close()` statements, but this
rule has always reported those, and keeping their behaviour avoids silently
dropping existing findings. An empty list reports every deferred and spawned
call. A deferred function literal is not itself reported unless it returns an
error; the statements in its body are checked like any other call
statements, so a discarded error there is reported once.

Fixtures cover deferred and spawned functions and methods, every default
exclusion, a replaced and an empty list, both switches turned off, the
selector and full-name fallbacks, explicitly instantiated generic functions
with one and two type arguments, function-valued fields and package
variables that a matching pattern still cannot exclude, `Fingerprint`
against `Eprintln`, `Fprintf` and `Printf`, literal bodies, and empty or
invalid patterns.

A read-only run with the default options covered 92 public `go-*` modules
and eight applications in an external application codebase. It found 31
findings, all of them bare call statements that the rule already reported
before this change: 21 in four `go-*` modules and 10 in two applications.
No call in a `defer` or `go` statement was reported, because every deferred
or spawned call that discards an error in that corpus matches the default
`exclude-calls` list. The run used the preset's original print pattern,
matched function values and did not strip type arguments; the later
narrowings can only add findings, and stripping type arguments can only
remove findings from deferred generic calls.
