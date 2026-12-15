# Ineffective Recover Rule Admission, 2026-12-04

## Defect

`recover` stops a panic only when a deferred function calls it directly:

```go
defer func() {
	handle := func() {
		if r := recover(); r != nil {
			log.Print(r)
		}
	}
	handle()
}()
```

Here `recover` runs in a function the deferred function calls, so it returns
nil, the panic keeps unwinding, and the program crashes although the code
looks like it handles the panic. The same holds for `recover` directly in a
function literal that is invoked in place or started with `go`, because the
literal is not deferred. `defer recover()` in such a literal is also a no-op:
it runs too early, as the `test2` case of Go's
[`test/recover.go`](https://go.dev/test/recover.go) records. `defer recover()`
does work in a function that is itself deferred (`test4` there), so the rule
judges it by its enclosing function like a direct call. `go recover()` runs in
a new goroutine and never sees the panic. [Effective Go](https://go.dev/doc/effective_go#recover)
says "recover is only useful inside deferred functions", and the
[specification](https://go.dev/ref/spec#Handling_panics) makes the result nil
whenever "recover was not called directly by a deferred function". This is
rank 3 of the [expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler accepts every form. `go vet` and Staticcheck's default set do
not report them, and no Glippy rule covers them. revive's `defer` rule has
`recover` and `immediate-recover` options for nearby shapes, but revive is not
on our lint floor.

## Contract

The rule reports a call of the builtin `recover`, at its source range, when:

- it is the call of a `go` statement, `go recover()`; or
- the innermost function enclosing it, whether the call is direct or deferred
  as `defer recover()`, is a function literal that is invoked where it is
  written, `func() { ... }()` behind any number of parentheses, and that
  invocation is not the call of a `defer` statement. A literal started with
  `go` gets its own message.

## Near Misses

These do not report, and each has a fixture: `recover` in a deferred
literal, in a parenthesized deferred literal, in a named function deferred by
name, in a method, in a literal stored in a variable and deferred later, in a
literal passed to a helper that defers it, in a returned literal,
`defer recover()` inside a deferred literal and inside a method deferred by
name, a local function named `recover` that shadows the builtin, and a
function named `recoverValue`.

## False-Positive Boundary

A report is a `recover` call whose enclosing literal runs in place or in a
new goroutine, so it cannot be the deferred function that sees the panic; a
false positive would need a deferred caller the rule cannot see, and an
invoked-in-place literal has none. A deliberate nil-returning call, for
example in an example of the pitfall, needs a reasoned suppression. Named
functions and stored or passed literals are not reported, because they may be
deferred elsewhere, so `defer recover()` directly in `main` is missed and the
rule is a lower bound.

## Preset

The defect is incorrect behavior, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category, as
case-folded-literal-mismatch was. Promotion is a separate change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell the builtin from a shadowing declaration. It
walks each file once, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Moving the call into the deferred function can change
which panics are stopped.

## Frequency, Cost, And Dogfood

The survey's prototype found no `recover` inside a non-deferred literal. A
read-only run of the implemented rule over the external application
codebase's Go applications at `34d19cd7f0` and every module under the local
`go-*` checkouts reported nothing. Eight local library checkouts had type
errors from work in progress and were skipped. The rule is preventive.

The file walk keeps a syntax stack and does constant work per node, with no
extra package loading. The focused benchmark is
`BenchmarkIneffectiveRecoverPackageAnalysis`.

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
`-A ineffective-recover` while they fix them. The roadmap lists it under
Pending Adoption-Affecting Changes.
