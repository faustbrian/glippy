# Test Parallelism Rules Admission, 2026-12-12

## Defects

`go test` runs a package's tests one after another unless they call
`t.Parallel`. Two shapes waste that:

```go
func TestParse(t *testing.T) { // never parallel among the package's tests
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
		})
	}
}
```

Subtests that call `t.Parallel` pause until the parent's function
returns and then run in parallel only with each other, so the parent
still runs alone; a parent that calls `t.Parallel` while none of its
subtests do runs them in turn. And a suite of independent tests that
never calls `t.Parallel` takes far longer than it needs to, and races
between tests stay hidden. These are golangci-lint's tparallel and
paralleltest checks, two of the policy checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at test parallelism.
`defer-before-parallel-subtests` reports cleanup that runs before
parallel subtests start, and `parallel-test-mutates-process-state` and
`parallel-test-assigns-package-variable` report parallel tests that
share state. None reports a missing or mismatched `t.Parallel`.

## Contracts

Both rules check Test functions in `_test.go` files and the function
literals they pass directly to their own `t.Run`, and count a call on
the function's own testing parameter anywhere in its body, outside
nested function literals.

`parallel-subtests-without-parallel-parent`, adapted from tparallel,
reports a Test function whose subtests call `t.Parallel` while it does
not, and, under the message key
`parallel-parent-without-parallel-subtests`, one that calls `t.Parallel`
and has subtests none of which does.

`missing-parallel-test`, adapted from paralleltest, reports a Test
function that does not call `t.Parallel`, and, under the message key
`missing-parallel-subtest`, each such subtest literal that does not,
unless the function calls `t.Setenv` or `t.Chdir`, which panic in a
parallel test.

## Near Misses

Each has a fixture: a parallel test with parallel subtests, a test that
calls `t.Setenv` with a subtest that calls `t.Chdir`, a parallel test
whose only `t.Run` is inside a function literal and whose other
`t.Parallel` is inside a goroutine, a parallel test with a subtest run
on another testing value and a named subtest function, and a helper
that is not a Test function.

Positive fixtures cover a serial test with a parallel subtest, a
parallel test with serial subtests in a loop, a test without subtests,
and a test whose testing parameter is unnamed.

## False-Positive Boundary

Both claims are exact: a reported test or subtest does not call
`t.Parallel` where the message says. Whether it can is not: tests that
change process state through other means, share fixtures or measure
timing must stay serial, and a named subtest function or a helper that
runs subtests is not followed.

## Presets

`parallel-subtests-without-parallel-parent` joins `pedantic` and
`missing-parallel-test` joins `restriction`, as the gap analysis
proposed.

## Tier, Generated Files, Versions, And Suppressions

The rules need types to recognize testing methods. They walk each Test
function once, skip generated files and packages with type errors,
support Go 1.25 and later, and honor ordinary suppressions.

## Fix

No fix is offered, because whether a test can run in parallel is a test
decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports:

- `parallel-subtests-without-parallel-parent`: 961 tests, 200 in the
  private application monorepo. 940 call `t.Parallel` with serial
  subtests, often table tests whose cases share a fixture; 21 have
  parallel subtests under a serial test, such as a loop of parallel
  round-trip cases.
- `missing-parallel-test`: 18,521 tests and subtests, 3,105 in the
  private application monorepo, 5,346 of them subtests. Much of the
  private monorepo and several Golib modules run their tests serially by
  design, which is why the rule is opt-in.

Seven go-identity and go-passkey modules did not load because of
in-progress work and were not analyzed.

## Compatibility

These are new rules in the `pedantic` and `restriction` presets, which
only exact rule selection enables; they do not change any default
profile or existing rule, so they are a minor change.
