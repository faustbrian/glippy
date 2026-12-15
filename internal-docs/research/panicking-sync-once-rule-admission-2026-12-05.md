# Panicking Sync Once Rule Admission, 2026-12-05

## Defect

[`sync.Once.Do`](https://pkg.go.dev/sync#Once.Do) documents that if its
function panics, Do considers it returned, and future calls of Do return
without calling it. A panic during lazy initialization therefore runs once,
and every later caller skips the function and works with whatever
half-built state it left:

```go
once.Do(func() {
	page = template.Must(template.ParseFiles(path))
})
```

If the first caller recovers, for example in an HTTP server that recovers
handler panics, the program keeps running with `page == nil` and fails far
from the cause. [`sync.OnceFunc`, `OnceValue` and
`OnceValues`](https://pkg.go.dev/sync#OnceFunc) repeat the panic on every
call instead. DEVELOP-6621 lists the case.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the code. `direct-panic`, an
opt-in restriction rule, reports every explicit panic, wherever it is; no
rule looks at panics specifically inside `sync.Once.Do`.

## Contract

Inside a function literal passed directly to `sync.Once.Do`, not counting
nested function literals, the rule reports:

- each call of the builtin `panic`;
- each call of a Must function or method, named as `undocumented-must-call`
  defines it: `Must` alone or followed by an uppercase letter, digit or
  underscore, including generic instantiations such as `MustPair[A, B]`.

Two kinds of Must call are exempt. A Must function, not a method, called
only with constant arguments either always or never panics, and tests
catch it. A Must helper whose first parameter is a `testing` value fails
the test instead of panicking.

Calls after a top-level deferred `recover` in the literal are not
reported, because their panic stays inside the function.

## Near Misses

Each has a fixture and does not report:

- `regexp.MustCompile("^[a-z]+$")` with a constant pattern, which
  `invalid-regexp` also checks;
- `MustacheRender`, whose name only starts with the letters;
- a testing helper `MustHelper(t, value)`;
- a panic after a leading `defer func() { _ = recover() }()`;
- a panic inside a nested function literal;
- the same panic in `sync.OnceFunc`, which repeats it on every call.

The positive fixtures add a zero-argument method `config.MustLoad()`, a
method with a constant argument `db.MustAcquire("primary")`, and a generic
`MustPair[int, string](...)`.

## False-Positive Boundary

Within the contract the function can panic and leave the Once done. Some
programs treat such a panic as fatal and never recover it, and for them the
report is noise. That is why the rule is opt-in. Panics from other callees,
from indexing or from nil dereferences are not found.

## Preset

The rule asks for a coding discipline, explicit errors over panics in lazy
initialization, rather than reporting a certain defect, so it is admitted to
the opt-in `restriction` preset with the correctness and safety categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `sync.Once`, the builtin and constant
arguments. It visits each file once, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Moving to `sync.OnceValues` changes the function's
signature and every caller.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported nothing, and neither does Glippy
itself. Those modules call a `Do` method with a function literal in 517
places, and none of the `sync.Once` ones panics or calls a `Must` function
with a non-constant argument. The rule is preventive.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.
