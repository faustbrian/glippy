# Test Context Not T Context Rule Admission, 2026-12-04

## Defect

A test that starts work with a root context gives that work no lifetime:

```go
func TestFetch(t *testing.T) {
	item, err := client.Fetch(context.Background(), "id")
	// ...
}
```

Since Go 1.24, `testing.T`, `B`, `F`, and `TB` have a `Context` method whose
context is canceled just before the test's cleanup functions run. Work
started with `context.Background()` or `context.TODO()` instead has no
deadline tied to the test, so goroutines and requests it starts can outlive
the test and leak into the next one. The
[Google style guide](https://google.github.io/styleguide/go/decisions#contexts)
asks tests to use the test's context. This is rank 9 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler and `go vet` do not report it. The `modernize` analyzer
`testingcontext` rewrites only `context.WithCancel(context.Background())` with
an otherwise unused cancel, in four applications. Glippy's restriction rules
`context-background` and `context-todo` find the calls when `include-tests`
is set, but do not name the test's context.

## Contract

In `_test.go` files the rule reports a `context.Background()` or
`context.TODO()` call, at its source range, when a function or function
literal enclosing it has a named, non-blank parameter of type `*testing.T`,
`*testing.B`, `*testing.F`, or `testing.TB`. The message names the nearest
such parameter, so a subtest's `t` wins over its parent's.

It does not report a call inside a callback passed to a testing `Cleanup`
method, because the test's context is already canceled there, or a call whose
result is stored by an assignment or declaration in a variable that a
`Cleanup` callback in the same test uses, the case the survey marked unsafe.

## Near Misses

These do not report, and each has a fixture: package-level root contexts,
`TestMain`, helpers without a testing parameter, a call inside a `Cleanup`
callback, a context stored in a variable that a `Cleanup` callback uses,
blank testing parameters, a look-alike `Background` method, a call that
already uses `t.Context()`, and non-test files.

## False-Positive Boundary

A report is a test-scoped call that could use the test's context. Work that
must outlive the test by design, such as a shared server started once, needs
a reasoned suppression. A context stored first and used by a cleanup
registered from another function is not tracked and would be a false
positive.

## Preset

The rule joins the `pedantic` preset with the style and maintainability
categories, as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `context` functions, testing types, and
`Cleanup` methods. It walks each test file once, skips generated files and
packages with type errors, supports Go 1.25 and later, so `Context` always
exists, and honors ordinary suppressions.

## Fix

No fix is offered. The survey found the rewrite unsafe where the context is
used during cleanup, and a test's context is canceled when the test ends,
which changes behavior for work that must outlive it.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported
15,278 application and 24,965 library test calls; the survey's `rg` count
was 17,173 and 27,795 before excluding helpers without a testing parameter,
cleanup code, and package-level contexts. Sampled hits pass
`context.Background()` to the code under test in table and edge-case tests.
Each is a real instance and none is a defect. The volume is why the rule is
pedantic. Eight local library checkouts had type errors from work in progress
and were skipped.

The file walk keeps a syntax stack; a call inside an assignment also walks
the enclosing testing function once for `Cleanup` uses. The focused
benchmark is `BenchmarkTestContextNotTContextPackageAnalysis`.

## Compatibility

This is a new rule in the pedantic preset and does not change the default
preset or any existing rule, so it is a minor change. The curated pedantic
profile, which enables `pedantic`, now includes it.
