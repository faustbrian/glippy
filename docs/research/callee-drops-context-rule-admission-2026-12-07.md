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
load that belongs to a module, by repeating over the declarations until no
new function is found, so recursion and mutual recursion end.

The rule reports a static call to such a function when the call is in a
function, or a function literal nested in one, that has a
`context.Context` or `*http.Request` parameter, and the callee is declared
in the caller's module. The message names the chain from the callee to the
constructor, as in `Warm -> Refresh -> context.Background`.

## Comparison With contextcheck

contextcheck v1.1.6 (github.com/kkHAIKE/contextcheck) works on SSA. It
marks a function without a context as invalid when it passes any context
to a call, not only one built with `Background` or `TODO`, and it follows
function literals and goroutines the function starts. It treats a function
as having a context when a parameter or a captured variable is a
`context.Context`, or when it is an HTTP handler, and it skips functions
that return a context. It honours `//nolint:contextcheck` on a function's
doc comment and `// @contextcheck(req_has_ctx)`.

This rule differs on purpose:

- It counts only `context.Background` and `context.TODO` as roots. A
  helper that passes a context it got elsewhere, such as from a struct
  field, does not drop the caller's context, and contextcheck exempts the
  field case too.
- It does not look inside function literals in the callee. A helper that
  starts a goroutine for detached work with `context.Background()` is a
  common, intended pattern, and a callback stored for later may run long
  after the caller returns. contextcheck reports both.
- Any `*http.Request` parameter puts the request's context in scope, not
  only the `(http.ResponseWriter, *http.Request)` shape. A function that
  has the request can call `request.Context()`.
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

A report means the callee, on some path, runs code under a context that
does not derive from the one the caller holds. The rule does not prove the
path runs, and it does not know whether the callee's work is meant to
outlive the caller. Work that must outlive the caller should still take the
caller's context and detach it with `context.WithoutCancel`, which keeps
its values, so the fix is available in both cases.

## Hit Run

PENDING

## Preset

PENDING

## Limitations

- Calls inside function literals in the callee are not followed.
- Only static calls to declared functions and methods are checked.
- A context held in a local variable or a struct field of the caller does
  not put a context in scope.
- Test files are neither checked nor used to learn callees.
