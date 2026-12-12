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
not and calls neither `t.Setenv` nor `t.Chdir`, which make `t.Parallel`
panic, and, under the message key
`parallel-parent-without-parallel-subtests`, one that calls `t.Parallel`
and has subtests none of which does, unless one of its subtests is run
by name or passes its `t` to a helper, which may call `t.Parallel`.

`missing-parallel-test`, adapted from paralleltest, reports a Test
function that does not call `t.Parallel`, and, under the message key
`missing-parallel-subtest`, each such subtest literal that does not,
unless the function calls `t.Setenv` or `t.Chdir`, which panic in a
parallel test.

## Differences From tparallel And paralleltest

- Both upstream linters follow subtest functions passed to `t.Run` by
  name; these rules check only function literals, and the tparallel rule
  stays silent about a parallel parent when a subtest is run by name or
  hands its `t` to a helper.
- tparallel reports a serial parent of parallel subtests even when the
  parent calls `t.Setenv`, where the fix it asks for panics; this rule
  does not.
- paralleltest descends into subtests below the first level; these rules
  check only a Test function's own subtests.
- paralleltest's `ignore-missing-subtests` option has no counterpart,
  since glippy has no per-message-key configuration; subtest findings
  have their own message key for suppressions.
- paralleltest's loop-variable check is not ported: from Go 1.22, the
  minimum here is 1.25, each iteration has its own variable.
- paralleltest's `check-cleanup` and tparallel's defer check are
  `defer-before-parallel-subtests`'s.

## Near Misses

Each has a fixture: a parallel test with parallel subtests, a test that
calls `t.Setenv` with a subtest that calls `t.Chdir`, a test that calls
`t.Setenv` with a parallel subtest, a parallel test with a serial
subtest run on another testing value and a named subtest function, a
parallel test whose subtest passes its `t` to a helper, and a helper
that is not a Test function.

Positive fixtures cover a serial test with a parallel subtest, a
parallel test with serial subtests in a loop and an unnamed-parameter
subtest, a test without subtests, a test whose only `t.Parallel` is in a
goroutine and whose only `t.Run` is in a function literal, a subtest
whose `t.Parallel` is in a helper, and a test whose testing parameter
is unnamed.

## False-Positive Boundary

A reported test or subtest does not call `t.Parallel` in its own body.
For `missing-parallel-test` that is not proof it never runs in
parallel: a helper or method value may call `t.Parallel`, which the rule
does not follow. The tparallel rule stays silent in the cases where it
cannot see the subtests. Whether a test can run in parallel is not
exact either: tests that change process state through other means,
such as `os.Setenv` or `cryptotest.SetGlobalRandom`, share fixtures or
measure timing must stay serial.

## False-Negative Boundary

Subtests run by name, subtests below the first level, and `t.Run` on an
alias of `t` are not checked, and a test whose subtest hands its `t` to
a helper is not reported by the tparallel rule.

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

- `parallel-subtests-without-parallel-parent`: 661 tests, 135 in the
  private application monorepo. 640 call `t.Parallel` with serial
  subtests, often table tests whose cases share a fixture, such as
  go-adaptive-throttle's `TestGoogleSREReferenceEquationBoundaries`; 21
  have parallel subtests under a serial test, such as go-identity's
  `TestGeneratedIDsRoundTrip`, whose 16 parallel round-trip subtests run
  only after the rest of the package's tests. Before subtests run by
  name or handing `t` to a helper silenced the parent case, it reported
  961.
- `missing-parallel-test`: 18,521 tests and subtests, 3,105 in the
  private application monorepo, 5,346 of them subtests, such as
  go-money's `TestSQLMoneyScanRejectsOversizedInputsWithoutCopying`, an
  independent table test that could run in parallel. Much of the private
  monorepo and several Golib modules run their tests serially by design,
  which is why the rule is opt-in.

Seven go-identity and go-passkey modules did not load because of
in-progress work and were not analyzed.

## Compatibility

`parallel-subtests-without-parallel-parent` joins the `pedantic` preset,
so it adds findings for the `pedantic` profile and for any `lint.presets`
that includes pedantic; `missing-parallel-test` is in `restriction`,
which only exact rule selection enables. Neither changes an existing
rule, so this is a minor change with release notes.
