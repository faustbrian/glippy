# Missing Parallel Test Rule Admission, 2026-12-12

## Defect

`go test` runs a package's tests one after another unless they call
`t.Parallel`, so a suite of independent tests that never calls it takes
far longer than it needs to, and races between tests stay hidden. This
is golangci-lint's paralleltest check, one of the policy checks
DEVELOP-6751 ports. Its companion tparallel follows in its own change.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at test parallelism.
`defer-before-parallel-subtests`, `parallel-test-mutates-process-state`
and `parallel-test-assigns-package-variable` report parallel tests that
misuse cleanup or shared state; none reports a missing `t.Parallel`.

## Contract

`missing-parallel-test`, adapted from paralleltest, checks Test
functions in `_test.go` files and the function literals they pass
directly to their own `t.Run`, and counts a call on the function's own
testing parameter anywhere in its body, outside nested function
literals. It reports a Test function that does not call `t.Parallel`,
and, under `missing-parallel-subtest`, each subtest literal that does
not, unless the function calls `t.Setenv` or `t.Chdir`, which panic in a
parallel test.

Differences from paralleltest: paralleltest follows subtests passed by
name and descends below the first level, and its `ignore-missing-subtests` option
has no counterpart, but subtest findings have their own message key. Its
loop-variable check is moot from Go 1.22, and its `check-cleanup` belongs
to `defer-before-parallel-subtests`.

## Near Misses

Fixtures cover a parallel test, `t.Setenv` with a `t.Chdir` subtest and
with a parallel subtest, a serial subtest run on another testing
value, a named subtest, and a helper that is not a Test function.
Positive fixtures cover serial tests, a test without subtests, a test
whose only `t.Parallel` is in a goroutine and only `t.Run` in a function
literal, serial and unnamed-parameter subtests, subtests that call
helpers, and an unnamed testing parameter.

## False-Positive And False-Negative Boundaries

A reported test or subtest does not call `t.Parallel` in its own body.
That does not prove it never runs in parallel, since a helper or method
value may call it, and many tests must stay serial, such as those that
use `os.Setenv` or `cryptotest.SetGlobalRandom`, share fixtures or
measure timing. Subtests run by name, below the first level, or through
an alias of `t` are not checked.

## Preset, Tier And Fix

The rule joins `restriction`, as the gap analysis proposed. It needs
types to recognize testing methods, walks each Test function once, skips
generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions. No fix is offered, because
whether a test can run in parallel is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 18,521 tests and subtests,
3,105 in the private monorepo and 5,346 of them subtests, such as
go-money's independent `TestSQLMoneyScanRejectsOversizedInputsWithoutCopying`.
Much of the corpus runs serially by design, so the rule is opt-in.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
