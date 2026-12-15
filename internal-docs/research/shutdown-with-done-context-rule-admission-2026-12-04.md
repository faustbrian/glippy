# Shutdown With Done Context Rule Admission, 2026-12-04

## Defect

Graceful shutdown usually starts when a signal context is canceled. Passing
that same context to `Shutdown` hands it a context that is already done:

```go
<-ctx.Done()
return server.Shutdown(ctx)
```

`http.Server.Shutdown` closes the listeners and then waits for active
connections until its context ends, so with a canceled context it returns
`context.Canceled` at once and in-flight requests are cut off. A context
derived from the canceled one, as in
`context.WithTimeout(ctx, 10*time.Second)`, is canceled too, so the common
"give it a timeout" repair does not help. spf13's go-skills playbook
(`go/references/http.md`, "Graceful Shutdown") calls for a fresh context,
and the [expert guidance survey](go-expert-guidance-2026-12-04.md) ranks
the check 14th.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the call. `go vet`
`lostcancel` checks only that a cancel function is called. No Glippy rule
covers it.

## Contract

The rule reports the context argument of a call to any function or method
named `Shutdown` whose first parameter is a `context.Context`, when that
argument is a local variable or parameter known to be canceled:

- inside a `select` case that receives from its `Done` channel;
- after a statement that receives from its `Done` channel, in the same or an
  enclosing block; or
- when it was assigned from `context.WithCancel`, `WithDeadline`,
  `WithTimeout`, their `Cause` forms, or `WithValue` over such a context.

Cancellation is permanent, so a variable stays known done until it is
assigned again. A function literal is walked with the contexts known done
where it appears, minus any the enclosing function assigns anywhere, because
the literal may run later.

## Near Misses

These do not report, and each has a fixture: `context.Background`, a
context built with `context.WithoutCancel`, `Shutdown` methods without a
context parameter, a call before the receive, another `select` case, a
receive inside an `if`, a reassignment in between, also inside a branch, a
select case or range clause that assigns the variable, a reassignment from a
closure or through a pointer, another context's `Done`, a context in a
struct field or package variable, an `Err` check, a parameter that shadows
the done variable, a deferred closure followed by a reassignment, and a
function containing `goto`.

## False-Positive Boundary

Within the contract a report is a context that is canceled on every path to
the call, so `Shutdown` cannot drain. A deliberate immediate shutdown with
a canceled context needs a reasoned suppression. Variables that may change
outside straight-line statements are not tracked, and functions with `goto`
are skipped, so the rule misses some real cases rather than report doubtful
ones.

## Preset

The defect is incorrect behavior, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category; promotion is a
separate change with its own noise evidence.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `context` functions, the `Shutdown`
signature, and variable identity. It walks each function's statements once
in source order, without the control-flow graph, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. The shutdown timeout is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over every module under the application codebase's `apps`
and the local `go-*` checkouts reported nothing, matching the survey's
0 / 0 for the direct shape. The rule is preventive.

Each function is visited once to collect assignments and once to walk its
statements, with set copies per nested block. The focused benchmark is
`BenchmarkShutdownWithDoneContextPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.

## Promotion To Correctness, 2026-12-12

DEVELOP-6724 gathers the noise evidence this record asks for. A
read-only run on 2026-12-12 over 248 Golib modules, seven of which did
not load, and nine private application modules reports nothing, so the
rule has no false positive in the corpus, and its fixtures pin the
shapes it leaves alone. On go-identity, a default-profile run without
the cache took 3.0 seconds before the promotion and 2.7 seconds after,
and 1.0 second warm in both, so the added rules cost nothing measurable.

The rule now belongs to both `correctness` and `suspicious`, so
configurations that select only `suspicious` keep it. The release notes
of the next minor release must announce it as an adoption-affecting
change: projects on the `default` and `recommended` profiles see its
findings for the first time and can allow it with
`-A shutdown-with-done-context` while they fix them. The roadmap lists
it under Pending Adoption-Affecting Changes.
