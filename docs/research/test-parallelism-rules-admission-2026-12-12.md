# Test Parallelism Rules Admission, 2026-12-12

## Defects

`go test` runs a package's tests one after another unless they call
`t.Parallel`. Subtests that call it pause until the parent's function
returns and run in parallel only with each other, so a serial parent
still runs alone; a parallel parent with serial subtests runs them in
turn; and tests that never call it make the suite slower and keep races
between tests hidden. These are golangci-lint's tparallel and
paralleltest checks, two of the policy checks DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at test parallelism.
`defer-before-parallel-subtests`, `parallel-test-mutates-process-state`
and `parallel-test-assigns-package-variable` report parallel tests that
misuse cleanup or shared state; none reports a missing or mismatched
`t.Parallel`.

## Contracts

Both rules check Test functions in `_test.go` files and the function
literals they pass directly to their own `t.Run`, and count a call on
the function's own testing parameter anywhere in its body, outside
nested function literals.

`parallel-subtests-without-parallel-parent`, adapted from tparallel,
reports a Test function whose subtests call `t.Parallel` while it does
not and calls neither `t.Setenv` nor `t.Chdir`, which make `t.Parallel`
panic, and, under `parallel-parent-without-parallel-subtests`, one that
calls `t.Parallel` while none of its subtests does, unless a subtest is
run by name or passes its `t` to a helper, which may call `t.Parallel`.

`missing-parallel-test`, adapted from paralleltest, reports a Test
function that does not call `t.Parallel`, and, under
`missing-parallel-subtest`, each subtest literal that does not, unless
the function calls `t.Setenv` or `t.Chdir`.

Differences from upstream: both linters follow subtests passed by name,
paralleltest descends below the first level, and tparallel reports a
serial parent that calls `t.Setenv`, where the fix it asks for panics.
paralleltest's `ignore-missing-subtests` option has no counterpart, but
subtest findings have their own message key. Its loop-variable check is
moot from Go 1.22, and its `check-cleanup` and tparallel's defer check
belong to `defer-before-parallel-subtests`.

## Near Misses

Fixtures cover a parallel test with parallel subtests, `t.Setenv` with a
`t.Chdir` subtest and with a parallel subtest, a serial subtest run on
another testing value, a named subtest, a subtest that passes `t` to a
helper, and a helper that is not a Test function. Positive fixtures
cover a serial test with a parallel subtest, a parallel test with serial
and unnamed-parameter subtests, a test without subtests, a test whose
only `t.Parallel` is in a goroutine and only `t.Run` in a function
literal, a subtest whose `t.Parallel` is in a helper, and an unnamed
testing parameter.

## False-Positive And False-Negative Boundaries

A reported test or subtest does not call `t.Parallel` in its own body.
For `missing-parallel-test` that does not prove it never runs in
parallel, since a helper or method value may call it, and many tests
must stay serial, such as those that use `os.Setenv` or
`cryptotest.SetGlobalRandom`, share fixtures or measure timing. Subtests
run by name, below the first level, or through an alias of `t` are not
checked.

## Presets, Tier And Fix

`parallel-subtests-without-parallel-parent` joins `pedantic` and
`missing-parallel-test` joins `restriction`, as the gap analysis
proposed. Both need types to recognize testing methods, walk each Test
function once, skip generated files and packages with type errors,
support Go 1.25 and later, and honor ordinary suppressions. No fix is
offered, because whether a test can run in parallel is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
private application monorepo, apart from two applications under rework,
reports:

- `parallel-subtests-without-parallel-parent`: 661 tests, 135 in the
  private monorepo. 640 call `t.Parallel` with serial subtests, often
  table tests sharing a fixture, such as go-adaptive-throttle's
  `TestGoogleSREReferenceEquationBoundaries`; 21 have parallel subtests
  under a serial test, such as go-identity's `TestGeneratedIDsRoundTrip`.
  Before the silencing cases above it reported 961.
- `missing-parallel-test`: 18,521 tests and subtests, 3,105 in the
  private monorepo and 5,346 of them subtests, such as go-money's
  independent `TestSQLMoneyScanRejectsOversizedInputsWithoutCopying`.
  Much of the corpus runs serially by design, so the rule is opt-in.

Seven go-identity and go-passkey modules did not load because of
in-progress work and were not analyzed.

## Compatibility

`parallel-subtests-without-parallel-parent` adds findings for the
`pedantic` profile and any `lint.presets` that includes pedantic;
`missing-parallel-test` needs exact rule selection. Neither changes an
existing rule, so this is a minor change with release notes.
