# Dropped Context Cancellation Rule Admission, 2026-12-05

## Defect

On a path where the caller's context is done, a function returns a new
error that does not carry the cancellation:

```go
select {
case <-ctx.Done():
	return errors.New("worker stopped")
case job := <-jobs:
	return run(job)
}
```

The operation failed because the caller gave up or its deadline passed,
but `errors.Is(err, context.Canceled)` is now false all the way up. Logs,
metrics and alerts count a client hang-up as a server failure, and retry
logic cannot tell an expired deadline from a fault. The
[context package](https://pkg.go.dev/context) documents `Err` and
`context.Cause` as the way to report why a context is done. This is
DEVELOP-6606's second candidate, part of DEVELOP-6600.

## Existing Coverage

No Glippy rule, go vet analyzer or errorlint check looks at this.
`unwrapped-error-format` reports `fmt.Errorf("...: %v", ctx.Err())`, which
also drops the cancellation, but not a new error that never mentions it.

## Contract

In a function whose last result is `error`, the rule reports the last
result of a `return` that is a new error, on a path where the operation's
context is known to be done:

- a path is cancelled inside the body of a select case that receives from
  `Done()`, and inside the then branch of an `if` whose condition, or one
  operand of an `&&` chain in it, is `X.Err() != nil`, `v != nil` where the if's
  init assigns `v` from `X.Err()`, a comparison with `context.Canceled` or
  `context.DeadlineExceeded`, or `errors.Is` with one of them as target;
- the operation's context is a `context.Context` parameter, the `Context()`
  of an `*http.Request` parameter, or a local variable assigned once from
  `context.WithCancel`, `WithCancelCause` or `WithValue` of one of those;
- a new error is a call to `errors.New`, a call to `fmt.Errorf` with no
  `%w`, or a package-level error variable other than `context.Canceled` and
  `context.DeadlineExceeded`.

## Near Misses

These do not report, and each has a fixture: returning `ctx.Err()`,
`context.Cause(ctx)`, `context.Canceled` or a `%w` wrap of any of them;
`nil`, local variables, other calls and composite literals, which may
carry the cause; code after a cancelled `select` or `if`, else branches,
and `||` conditions; returns inside function literals, which are checked as
functions of their own; functions without an error result; a component's
own lifetime context, such as a struct field, whose expiry means the
component is closed and `ErrClosed` is right; a context with its own
deadline from `WithTimeout` or `WithDeadline`, whose expiry the function
may report as its own timeout, including `errors.Is(budget.Err(),
context.DeadlineExceeded)`; a condition that also requires the operation's
context to be live as any operand of its `&&` chain, such as
`ctx.Err() == nil && retry && errors.Is(err, context.DeadlineExceeded)`;
and test files.

## False-Positive Boundary

The first run, which treated every context as the operation's, reported 44
production returns. 21 of those checked a component's own lifetime or an
inner timeout budget, such as go-http-client's `client.context` returning
`ErrClientClosed` and go-queue's workers returning
`ErrQueueHasBeenClosed`; those returns are right and are now excluded. The
boundary that remains is a public API that maps every failure, including
cancellation, to a package-owned error on purpose so that no cause leaks.
The rule cannot see that intent.

`errors.Is(err, context.DeadlineExceeded)` and `err ==
context.DeadlineExceeded` on an error variable count whatever context
produced the error. A function that runs a call under its own budget, as
in `budget, stop := context.WithTimeout(ctx, d)` followed by
`if errors.Is(err, context.DeadlineExceeded) { return ErrTimeout }`, is
reported even though its own timeout, not the caller's, ran out. Checking
`budget.Err()` instead, which the rule treats as a foreign context, or a
suppression with a reason, expresses that.

The rule also misses or over-reports these shapes, each listed in its
known limitations: aliases not derived with a `context.With` function,
such as `ctx := r.Context()` or `ctx := parent`, are not recognised; a
closure's captured context is not its operation's context; a context
parameter the function reassigns still counts; and a `WithCancel` context
that the function cancels itself still counts, so a function that stops
its own work that way and returns a package error is reported.

## Frequency And Classification

A read-only run over the 266 modules under the application monorepo's
`apps` and `~/Developer/golib` found 23 reports, all in production code:

- 19 are go-identity's public HTTP handlers, rate limiters, risk executors
  and session stores, which return `ErrUnavailable`, `ErrRateUnavailable`,
  `ErrEvidenceUnavailable` or `ErrBrowserDeviceDenied` by design, so that
  no backend cause reaches a client;
- 2 are application A's gateway, which records the cancellation for its own
  telemetry before returning an opaque rejection, and its serve command, which
  reports any startup failure as `ErrConfiguration`;
- 1 is application B's carrier event index failure policy, which answers that it
  cannot classify a cancelled cause;
- 1 is go-workflow's worker, which, after cancellation, reports a
  processed result with an invalid decision as `ErrInvalidWorker`, a
  different failure.

None was confirmed as a defect.

## Preset

The rule joins the opt-in `restriction` preset. In our code the remaining
reports are deliberate boundary mappings, but in code without such a
boundary every report loses the cancellation, so a codebase can turn it on.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits function declarations and literals, skips
generated files, packages with type errors and test files, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

No fix is offered: whether to return `ctx.Err()`, `context.Cause(ctx)` or a
wrap is a design decision.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.

## Aliases And Budget Timeouts, 2026-12-13

DEVELOP-6723 asked whether the rule should follow budget timeouts and
context aliases. This section replaces the alias part of the shapes the
rule missed or over-reported above.

### Aliases

The rule now follows a local variable assigned once from the operation's
context, from an alias of it, or from a `WithCancel`, `WithCancelCause`
or `WithValue` derivation of either. `c := ctx`, `ctx := r.Context()`,
`var c = ctx` and chains such as `a := ctx; b := a` count. Such a
variable holds the operation's context wherever it is read, so the alias
adds no false-positive risk that the derived contexts did not already
carry.

A variable assigned more than once, or whose address is taken, stays
excluded even when every value it holds is the operation's. The rule
does not track which assignment reaches a read, and one unrelated value,
such as `c = other`, would make a report wrong.

A context parameter the function reassigns used to count whatever it
was reassigned to. That over-reported
`ctx, cancel = context.WithTimeout(ctx, d)`, which turns the parameter
into a budget, and `if ctx == nil { ctx = context.Background() }`. Up
to 375 non-test lines in `~/Developer/golib` match
`ctx, cancel := context.WithTimeout(ctx` or `WithDeadline(ctx`; those
in the parameter's own scope reassign it. A reassigned parameter now
counts only when every reassignment derives it with `WithCancel`,
`WithCancelCause` or `WithValue` from itself or another operation
context, as in `ctx = context.WithValue(ctx, k, v)`. Each such value is
the operation's context by induction over the assignments.

That check ignores a reassignment that cannot run before the read, so
it is not flow-insensitive. A reassignment may run before a read when
it comes earlier in the function, when a `for` or `range` loop encloses
both, or when the function uses `goto` anywhere. A hit run over private
application modules showed why: a handler literal checked
`ctx.Err() != nil` and returned `errors.New("rejected")`, then
reassigned `ctx` from a stage helper that is not a `context.With`
function. Before this refinement that report was lost. The same
reasoning resolves `c := ctx; ctx = context.WithValue(c, k, v)`, because
the read of `ctx` in `c := ctx` comes before the reassignment. Inside a
loop that encloses both, that cycle is not resolved and is missed.

For the same reason, `r.Context()` now counts only when the request
parameter's type is exactly `*http.Request` and the function neither
reassigns it, as in `r = r.WithContext(other)`, nor writes through
`*X` of type `http.Request` or to a `Request` field, as in
`*r = *r.WithContext(other)` or `w.Request = r.WithContext(other)`.
Each may attach a context that is not the caller's, and a `range`
loop that assigns `*r` or a `Request` field as its key or value counts
as such a write. Type aliases of `*http.Request` and `http.Request` are
unwrapped. A callee that writes `*r` is out of reach, so such a request
still counts.

The rule follows a non-parameter variable only when the function
declares it. A captured or package-level variable with one assignment
in the body may be read before that assignment runs, as in a closure
that checks `active.Err()` on a captured `active := s.lifetime` and
only then assigns `active = inner`.

A struct field stays excluded: it is a component's lifetime, as recorded
above. The `Context` method of any type other than `*http.Request`, a
context a closure captures, and an alias of a captured context taken
inside the closure stay excluded too.

### Budget Timeouts

A context from `WithTimeout`, `WithDeadline`, `WithTimeoutCause` or
`WithDeadlineCause` stays excluded, and so does an alias of one. When
such a budget is done, the [context package](https://pkg.go.dev/context)
gives three causes: its own deadline passed, its parent was done, or the
function called its own cancel. `budget.Err()` cannot tell them apart:
`DeadlineExceeded` comes from the budget's own deadline and from an
earlier parent deadline alike, and `Canceled` comes from the parent's
cancellation and from the function's own `stop()` alike. Returning a
package error such as `ErrTimeout` for an expired budget is the
function's own decision, and 21 of the first run's 44 reports, recorded
above, were such budgets or component lifetimes returning the right
error. Reporting them would bring those false positives back.

The parent's cancellation can be told apart only by checking the
parent. A condition such as `budget.Err() != nil && ctx.Err() != nil`
already counts, because its `ctx.Err() != nil` operand checks the
operation's context, and `ctx.Err() == nil` as an operand already marks
the branch as the budget's own expiry. `context.Cause(budget)` with a
`WithTimeoutCause` cause would also tell them apart, but the rule does
not read `Cause` conditions, and no report in the first run used one.

`X.Err() == nil` as an operand marks the branch live for any
`context.Context` X, not only the operation's. A function that turns
its parameter into a budget with
`ctx, cancel := context.WithTimeout(ctx, d)` and then checks
`errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil` has
said that its own budget is still running, so the deadline came from
elsewhere and the rule cannot tell whose it was. The nil-default form,
`ctx = context.Background()` when `ctx` is nil, is the same.

The final 2026-12-13 hit run went from 23 base reports to 16. The seven
dropped are go-identity rate limiters that do
`ctx, cancel := context.WithTimeout(ctx, d)` and then return
`ErrRateUnavailable` when `ctx.Err() != nil`. Their `ctx` is a budget,
so dropping them is intended.

A draft of this change also lost an eighth report, the handler literal
described above. The position check restored it.

### Evidence

New fixtures report the aliases above, a parameter reassigned with
`WithValue` and `WithCancel` of itself, an alias of a closure's own
parameter, and a budget check combined with the parent's. They do not
report a variable reassigned to an unrelated context, aliases of a
struct field, `context.Background()`, `WithoutCancel`, `WithTimeout` and
`WithTimeoutCause`, an address-taken alias, a variable assigned inside a
closure, a captured alias and an alias of a captured context inside a
closure, a parameter reassigned to a struct field, to
`context.Background()` or to a `WithTimeout` budget, the alias cycle
inside a loop, a non-request `Context` method and a reassigned request.
A check before a later reassignment by a helper is reported, and the
same shape inside a `for` loop, a `range` loop, a range-over-func loop,
nested loops left with a labeled `continue`, or a function with `goto`
is not, and neither is a check after a deferred reassignment. A
captured or package-level variable assigned once in the body, a budget
or nil-defaulted parameter checked live with `ctx.Err() == nil`, a
request overwritten through `*r` or a `Request` field, and a request
reached through an embedded field do not report either.

## Error Values From Budgets, 2026-12-13

DEVELOP-7407 found that `errors.Is(err, context.DeadlineExceeded)`,
`errors.Is(err, context.Canceled)` and `err == context.DeadlineExceeded`
marked a branch as cancelled whatever context produced `err`, and so
did every check nested inside such a branch. This section replaces the
comparison and `errors.Is` items of the contract above and withdraws
the over-report the false-positive boundary above accepted for them.

### Why The Path Existed

The first record lists the error-value check in the contract and the
rule's documentation as a cancelled path, on the reasoning that the
operation failed because its caller gave up. It gives no other reason
and no fixture beyond a function with no context at all. The same
record already names the budget over-report as a limitation, and none
of the 23 reports in its hit run was confirmed as a defect, so no
recorded true positive depends on this path.

### The Ambiguity

After `budget, stop := context.WithTimeout(ctx, d)`, an error that
matches `context.DeadlineExceeded` usually means the function's own
budget ran out. Returning a package error such as `ErrUpstreamTimeout`
there is the function's own decision. DEVELOP-6723 excluded such
budgets from the operation's context because `budget.Err()` cannot
tell the parent's cancellation from the budget's own deadline. An
error value carries the same ambiguity and less information: it may
have come from any context the call used.

### Decision

A comparison with `context.Canceled` or `context.DeadlineExceeded`,
`errors.Is` with one of them as the target, and `v != nil` now count
only when the tested value is the operation context's `Err()` or
`context.Cause`, a variable the `if` statement's init assigns from one
of them, or a variable the function declares and assigns only once,
from one of them. `context.Cause(ctx)` is nil until `ctx` is done, just
like `ctx.Err()`, so it is as unambiguous. So
`errors.Is(ctx.Err(), context.Canceled)` keeps counting, and so do
`if err := ctx.Err(); err == context.DeadlineExceeded`,
`context.Cause(ctx) != nil` and `err := ctx.Err()` on its own line
followed by `if errors.Is(err, context.Canceled)`. Any other
error counts only together with a check that the operation's context
is done, such as `ctx.Err() != nil` as another operand of the `&&`
chain, or when the check is nested inside a branch that is cancelled
for that reason.

We considered keeping the error-value path where the function has no
budget and the error came from a call that was given the operation's
context. That is not sound either. The callee may run its own
`WithTimeout`, such as a per-query or per-request timeout, and return
`DeadlineExceeded` while the caller's context is live. It may also
cancel a context it derived itself, for example to stop the losers of
a race, and return `Canceled`. Neither is visible from the caller, so
that class is dropped as well.

A once-assigned variable is followed only when the function declares
it, its one assignment is that declaration, the function does not
take its address and no closure assigns it. The declaration runs
before every read in its scope, and `goto` cannot jump over a
declaration, so the existing `mayRunBefore` reasoning is not needed:
a non-nil value shows that the operation's context was done when it
was assigned, and a done context stays done. A captured variable is
excluded, as for context aliases.

### What The Change Loses

The removed reports are not all ambiguous. A callee given the
operation's context often returns `ctx.Err()` itself, and then
`errors.Is(err, context.Canceled)` does reflect the caller's
cancellation. The rule cannot tell that error from one a budget inside
the callee produced, so it gives those reports up rather than keep
the false positives. A condition that adds `ctx.Err() != nil` keeps
such a report.

A read-only run over 248 golib modules and nine private application
modules found 16 reports on main and 15 with this change. The one
dropped report is an error classifier in a private module. It has no
context of its own and maps `errors.Is(cause, context.Canceled)` to a
package-owned error. The cause comes from its caller, so whether the
operation's context is done is unknown there. That is the ambiguous
case this change stops reporting, so dropping it is intended.

Otherwise the change only removes reports. Comparisons with a context
sentinel already counted for any error that was not a foreign
context's `Err()`. The one new kind of report is `v != nil` where `v`
is `context.Cause` of the operation's context, or a variable declared
once from it or from `Err()`. Each is nil until the operation's
context is done, so none of them can add a false positive.

### Limitations

These replace the error-value items in the limitations above:

- an error compared with a context sentinel counts only when it is the
  operation context's `Err()` or `context.Cause`, or assigned from one
  of them in the `if` statement's init or once in its declaration;
- a variable assigned from `ctx.Err()` more than once, captured by a
  closure or whose address is taken is not followed, so a check of it
  is missed;
- a callee's error that does reflect the caller's cancellation is
  missed unless the condition also checks `ctx.Err() != nil`.

### Evidence

New fixtures do not report a budget timeout mapped to
`ErrUpstreamTimeout` through `errors.Is`, `==` or a sentinel on the
left, the same check with a return nested inside it, a check of
`budget.Err()` assigned in the init, or a `Canceled` check on the
error of a call given the operation's context. They report the
budget check combined with `ctx.Err() != nil`, the budget check
nested inside `if ctx.Err() != nil`, and `ctx.Err()` assigned in the
init and compared with `errors.Is` or `==`,
`context.DeadlineExceeded == ctx.Err()`, `context.Cause(ctx) != nil`,
`errors.Is(context.Cause(ctx), context.Canceled)`, and variables
declared once from `ctx.Err()` or `context.Cause(ctx)`. They do not
report `context.Cause(budget) != nil`, a variable declared from
`budget.Err()`, one declared from `ctx.Err()` and then reassigned, one
whose address is taken, one a closure assigns, a range variable, or
one a closure captures.
The earlier fixture of a function without a context that checked a
call's error no longer reports, and the fixtures for parenthesised
`&&` chains and for `== nil` operands that do not mark a branch live
now test `errors.Is(ctx.Err(), context.Canceled)` inside the chain.
