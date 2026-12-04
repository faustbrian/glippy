# Error Message Match Rule Admission, 2026-12-04

## Defect

A test that identifies an error by its message breaks for the wrong reasons:

```go
if err == nil || err.Error() != "not found" {
	t.Fatalf("err = %v", err)
}
```

A message is written for people. Rewording it, wrapping it with more
context, or updating a dependency breaks the test, and a test that searches
the text can pass for the wrong error. The
[Google style guide](https://google.github.io/styleguide/go/decisions#test-error-semantics)
asks tests to check error semantics with `errors.Is` and `errors.As`, and
[Dave Cheney](https://dave.cheney.net/2016/04/27/dont-just-check-errors-handle-them-gracefully)
warns against inspecting `err.Error()`. This is rank 10 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md), which limits it
to tests because production code sometimes must match a third-party error
that has no sentinel or type.

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not report it. `errorlint`
reports `==` on errors, not comparisons of their messages. No Glippy rule
covers it.

## Contract

In `_test.go` files the rule reports an `Error()` call, at its source range,
on a value whose static type is an interface that implements `error`, when
the call is:

- an operand of `==` or `!=`, unless the other operand is the empty string,
  which checks that a message exists rather than which error it is;
- the tag of a `switch`;
- an argument of `strings.EqualFold`, which is an equality; or
- an argument of a `strings.Contains`, `HasPrefix`, or `HasSuffix` call that
  is negated with `!` or compared with `false`, as in
  `!strings.Contains(err.Error(), "x")`, the shape of a test that fails
  unless the message matches.

A node reports at most once, so `err.Error() != want.Error()` gives one
diagnostic.

## Near Misses

These do not report, and each has a fixture: `Error()` on concrete error
types, `errors.Is`, a message stored in a variable first, length and
ordering comparisons, a comparison with `""`, `strings.Index`, a negated
`strings` call on other strings, a non-negated `strings.Contains`, or one
compared with `true`, that fails a redaction test when the message leaks a
secret, `fmt.Sprint(err)`, `Error()` on a type
parameter, a tagless `switch`, and non-test files.

## False-Positive Boundary

The survey found prod hits matching third-party errors with no exported type
or sentinel, which is why the rule skips non-test files. In tests a report
can still be deliberate, and the
[Google decision](https://google.github.io/styleguide/go/decisions#test-error-semantics)
itself permits string checks that a message from the package under test has
a property, such as naming a parameter. Such checks, tests that pin an exact
message format next to an `errors.Is` check, and tests of errors from a
package without sentinels look the same as identification and need a
reasoned suppression. Redaction tests, which assert
that a message does not contain a secret, were the main false positives of
a first version that reported every `strings.Contains`; requiring the
negation removed them.

## Preset

The rule joins the `pedantic` preset with the style and maintainability
categories, as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to tell interface errors from concrete ones and to
resolve `strings` functions. It visits binary and unary expressions and
switch statements, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. The matching sentinel or error type, if one exists, is a
program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported 363
application and 1,074 library test hits; the survey's syntactic estimate was
716 and 1,561. Sampled hits compare `err.Error()` with expected text or
require a substring, such as `err.Error() != "kafka service startup
validation failed"` in `go-kafka` and `!strings.Contains(err.Error(),
"blank conformance fixtures")` in `go-library-tools`. Each is a real
instance; some also check `errors.Is` to pin the message format. Eight local
library checkouts had type errors from work in progress and were skipped.

Each visited node does constant work. The focused benchmark is
`BenchmarkErrorMessageMatchPackageAnalysis`.

## Compatibility

This is a new rule in the pedantic preset and does not change the default
preset or any existing rule, so it is a minor change. The curated pedantic
profile, which enables `pedantic`, now includes it.
