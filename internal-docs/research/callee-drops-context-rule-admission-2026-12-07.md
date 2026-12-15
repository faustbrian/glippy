# Callee Drops Context Rule Admission, 2026-12-07

## Defect

A function that holds a `context.Context` expects cancellation, deadlines
and request values to reach everything it calls. When it calls a helper
that takes no context and builds its own with `context.Background()` or
`context.TODO()`, the helper's work escapes the caller's cancellation and
deadline:

```go
func (s *Service) Handle(ctx context.Context) error {
	return s.refresh() // runs without ctx's deadline
}

func (s *Service) refresh() error {
	return s.store.Load(context.Background())
}
```

The call compiles and usually works, so the defect shows up only when a
request is cancelled or times out and the helper keeps running.

## Existing Coverage

`context-background` and the policy rule `context/no-background` report
`context.Background()` and `context.TODO()` where they are written.
`request-context-in-goroutine` and `errgroup-parent-context` cover other
local forms. None follows a call from a function that has a context into a
callee that starts its own. golangci-lint's contextcheck does, and this
rule is that cross-function part (DEVELOP-6740).

## Contract

A function of a module starts a root context when:

- it takes no `context.Context` and no `*http.Request` parameter,
- it returns no `context.Context`, and
- its own body, outside function literals, calls `context.Background` or
  `context.TODO`, or makes a static call to another function of the same
  module that starts a root context.

The facts are learned once per run from the syntax of every package in the
load that belongs to a module. Each function body is read once; the rule
then walks the reverse same-module call edges outward from the functions
that call a constructor themselves, so each function gets the shortest
chain and recursion and mutual recursion end.

The rule reports a static call to such a function when the call is in a
function, or a function literal nested in one, that has a
`context.Context` parameter or an `http.Request` parameter, by pointer or
by value, and the callee is declared
in the caller's module. The message names the chain from the callee to the
constructor, as in `Warm -> Refresh -> context.Background`.

## Comparison With contextcheck

contextcheck v1.1.6 (github.com/kkHAIKE/contextcheck) works on SSA. It
marks a function without a context as invalid when it passes any context
to a call, not only one built with `Background` or `TODO`, and it follows
function literals and goroutines the function starts. It treats a function
as having a context when a parameter or a captured variable is a
`context.Context`, or when it has an `*http.Request` parameter and is
either a `(http.ResponseWriter, *http.Request)` handler or calls the
request's `Context` method, and it skips functions that return a context.
It honours `//nolint:contextcheck` on a function's doc comment and `//
@contextcheck(req_has_ctx)`.

This rule differs on purpose:

- It counts only `context.Background` and `context.TODO` as roots. A
  helper that passes a context it got elsewhere, such as from a struct
  field, does not drop the caller's context, and contextcheck exempts the
  field case too.
- It does not look inside function literals in the callee. A helper that
  starts a goroutine for detached work with `context.Background()` is a
  common, intended pattern, and a callback stored for later may run long
  after the caller returns. contextcheck reports both.
- Any `http.Request` parameter, by pointer or by value, puts the request's
  context in scope, whether or not the function already calls its
  `Context` method. contextcheck needs the handler shape or a call to
  `Context`; a function that has the request can always make that call.
- Suppression uses glippy's own directives, not contextcheck's comments.
- Test files are skipped, both as callers and as callees.

## Near Misses

Fixtures pin each of these as not reported:

- the callee takes a context, including one that detaches it on purpose
  with `context.WithoutCancel(ctx)`;
- the callee uses a context stored in its receiver;
- the callee starts a goroutine literal that uses `context.Background()`;
- the callee returns a new context;
- the caller has no context in scope, including `main` and `init`;
- the callee is declared in another module or the standard library, such
  as `http.Get`;
- calls through an interface or a function value;
- recursive callees that never build a context;
- helpers declared in test files.

Positives cover `context.Background`, `context.TODO`, a root derived with
`context.WithTimeout(context.Background(), ...)`, a chain through a helper
in another package, a method chain, a generic method, a call inside a
function literal that captures the caller's context, a goroutine literal
in the caller, a request parameter, and a literal with its own context
parameter at package level.

## False-Positive Boundary

A report means the callee creates a context, on some path, that does not
derive from the caller's. The rule does not prove the
path runs, and it does not know whether the callee's work is meant to
outlive the caller. Work that must outlive the caller should still take the
caller's context and detach it with `context.WithoutCancel`, which keeps
its values, so the fix is available in both cases.

## Hit Run

A read-only run on 2026-12-07 covered the 92 `go-*` modules of the
library workspace and eight applications of an external application
codebase, one module at a time with test files included in the load.
One library module's tests do not type-check and were not analyzed, as
in earlier runs. The run found 107 calls:

| Source | Calls |
| --- | --- |
| go-service | 16 |
| go-scheduler | 13 |
| go-knapsack | 9 |
| go-money | 9 |
| go-kafka | 4 |
| go-verkle-tree | 4 |
| go-queue-control-plane | 3 |
| go-state-machine | 2 |
| go-transactional-outbox | 2 |
| go-hedge, go-lease, go-rabbitmq-queues, go-sequencer | 1 each |
| application A | 18 |
| application B | 11 |
| application C | 8 |
| application D | 4 |

I read the context constructor call of 13 distinct callees, six in the
libraries and seven in the applications, which together account for 40
of the 107 calls; the other calls were grouped by the callee chain in
their messages. Every call read is code that works as intended:

- Shutdown, drain, rollback and cleanup helpers build a fresh context
  with its own timeout because they must run after the caller's context
  is already cancelled. This is most of the run: the service and
  scheduler libraries' drain and shutdown paths, a lease manager's
  release, a hedging executor's disposal, and the applications' runtime
  shutdowns and pool closes.
- Decimal arithmetic in the money library passes `context.Background()`
  to an exact-arithmetic API that only uses it to bound a short CPU-bound
  operation, so callers of `Money.Add` and `RationalMoney.Round` are
  reported although no caller deadline matters there. One application
  has the same shape in its own amount type.
- Observation and callback paths that a client library invokes without a
  context, such as a consumer's rebalance hooks, dispatch with a new
  root, and two application components build a lifetime context with
  `context.WithCancel(context.Background())` when they are constructed.
- Configuration preparation and validation that reach a database once at
  start-up with `context.Background()`. These could take the caller's
  context, but they run before any request exists.

None of the 41 application calls carries a `//nolint:contextcheck`
directive. Run without the applications' configuration, contextcheck
v1.1.6 reports 36 of them at the same line and does not report the other
5; it also reports 61 lines this rule does not, mostly through function
literals and calls that pass a context from a struct field.

None of these is a confirmed defect, so nothing was filed. Several would
still read better with `context.WithoutCancel(ctx)`, which keeps the
caller's values while detaching cancellation.

## Preset

`restriction`. The rule reports exactly what it describes, a callee that
starts a root context under a caller that holds one, but the run shows
that most such callees do so on purpose: cleanup that must outlive the
caller and APIs that take a context for a bound that does not matter.
That is correct but noisy, so by the phase-two preset policy the rule is
opt-in rather than in the suspicious preset the ticket proposed. No
narrower form was found that keeps the real cases and drops the
intended ones without guessing from function names.

## Limitations

- Calls inside function literals in the callee are not followed. This also
  misses a literal the callee runs at once, such as one passed to
  `sync.Once.Do` or called immediately, which is a known false negative.
- A constructor that stores `context.WithCancel(context.Background())` in
  the value it returns, to bound that value's own lifetime, is reported
  when called with a context in scope, although the new root is intended.
- A callee that falls back to a root only when it has none, as in
  `if ctx == nil { ctx = context.Background() }` on a context it reads
  from elsewhere, is reported although callers that pass a context never
  reach the root.
- Only static calls to declared functions and methods are checked.
- A context held in a local variable or a struct field of the caller does
  not put a context in scope.
- Test files are neither checked nor used to learn callees.
