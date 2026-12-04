# Naked Return In Long Function Rule Admission, 2026-12-04

## Defect

A bare `return` in a long function hides what it returns:

```go
func parse(input string) (value int, err error) {
	// 40 lines that assign value and err on several paths
	return
}
```

The reader must scan back through the body to learn what each named result
holds, and a later edit that assigns a result in between silently changes
the return value. [Code Review Comments](https://go.dev/wiki/CodeReviewComments#named-result-parameters)
and the [Google style guide](https://google.github.io/styleguide/go/decisions#named-result-parameters)
allow bare returns only in short functions. This is rank 7 of the
[expert guidance survey](go-expert-guidance-2026-12-04.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck's default set do not report bare
returns. golangci-lint's `nakedret` is not on our lint floor, and no Glippy
rule covers them.

## Contract

The rule reports each bare `return` statement, at its source range, in a
function declaration or function literal that has named results and whose
body has more logical lines than the `maximum` option, 30 by default.
Logical lines are counted as `too-many-lines` counts them: physical lines
with Go tokens inside the body, excluding blank lines, comment-only lines,
and nested function literals. A bare return in a nested literal belongs to
that literal and is measured against its own length.

## Near Misses

These do not report, and each has a fixture: a function at the limit,
explicit returns of named results, unnamed results, functions without
results, a short closure inside a long function, and a function whose length
comes only from comments and blank lines.

## False-Positive Boundary

Every report is a bare return past the threshold, and the threshold is the
judgment: 30 lines follows the survey's prototype. A repository can raise
`maximum`, and a function that keeps its results in view, such as a state
machine, can keep a reasoned suppression.

## Preset

The rule joins the `style` preset with the style and maintainability
categories, as the survey recommends.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits function declarations and literals,
skips generated files, supports Go 1.25 and later, and honors ordinary
suppressions. The `maximum` option takes 1 to 10000.

## Fix

No fix is offered. Listing the named results is mechanical, because Go
rejects a bare return where a result is shadowed, but the survey admitted
the rule without a fix, so the rewrite is left to review.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go applications at
`34d19cd7f0` and every module under the local `go-*` checkouts reported 49
library production hits, as the survey estimated, and none in the
applications or tests. All 49 are in two long `go-identity` Postgres store
files, `password/postgres/phone_reset_completion_rate.go` (32) and
`otp/postgres/phone_reset_metadata.go` (17). They are real style instances,
not defects.

The rule counts lines only for functions with named results and at least one
bare return, sharing the token-line counter with `too-many-lines`. The
focused benchmark is `BenchmarkNakedReturnInLongFunctionFileAnalysis`.

## Compatibility

This is a new rule in the opt-in style preset and does not change the
default preset or any existing rule, so it is a minor change.
