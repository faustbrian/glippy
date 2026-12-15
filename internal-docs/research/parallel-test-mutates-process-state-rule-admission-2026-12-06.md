# Parallel Test Mutates Process State Rule Admission, 2026-12-06

This record admits `parallel-test-mutates-process-state` and
`parallel-test-assigns-package-variable`, candidate 3 of DEVELOP-6625.

## Defect

A test that calls `t.Parallel` runs at the same time as every other
parallel test in the package. The environment, the working directory and
package-level variables belong to the whole process, so a parallel test
that changes them changes what the other tests read while they run: a
relative `testdata` path opens the wrong file, a configuration test sees
another test's variable, and a replaced global serves another test's
fake. The failures depend on scheduling, and `go test -race` reports the
variable writes as data races.

The testing package treats the environment and directory cases as errors
itself: [`T.Setenv`](https://pkg.go.dev/testing#T.Setenv) and
[`T.Chdir`](https://pkg.go.dev/testing#T.Chdir) "cannot be used in
parallel tests or tests with parallel ancestors" and panic there.
Calling `os.Setenv` or `os.Chdir` directly gets around that check
without making the change any safer.

## Existing Coverage

`tenv`-style checks that suggest `t.Setenv` over `os.Setenv` exist in
other linters, but no glippy rule relates process state to `t.Parallel`.

## Contract

In a `_test.go` file, for each function or function literal with a
`*testing.T` parameter that calls `Parallel` on that parameter outside
nested function literals, both rules build the body's control-flow graph
with `golang.org/x/tools/go/cfg` and look at every statement reachable
from that call: the rest of its block and every block reachable from it,
including function literals and sequential subtests inside those
statements, which run while other parallel tests do. Every call is
assumed to return. Source order alone is not enough: in `if tc.env == ""
{ t.Parallel(); check(t); return }` followed by `os.Setenv("APP_MODE",
tc.env)`, the change only runs in the branch that stays sequential, so
it is not reported, while `if c { t.Parallel() }` followed by the same
call is. Each position is reported once. Range assignments inside
function literals in the reached statements are reported too.

- `parallel-test-mutates-process-state` reports direct calls of
  `os.Setenv`, `os.Unsetenv`, `os.Clearenv`, `os.Chdir`,
  `(*os.File).Chdir`, `syscall.Setenv`, `syscall.Unsetenv`,
  `syscall.Clearenv`, `syscall.Chdir` and `syscall.Fchdir`.
- `parallel-test-assigns-package-variable` reports an assignment,
  compound assignment, increment or `for ... = range` assignment whose
  target's root is a package-level variable of any package, through
  fields, indexes and dereferences, as in `mode = x`, `cache[k] = v`,
  `config.Timeout = d` or `http.DefaultClient = c`.

Helpers called from the test are not followed. A helper that changes
this state usually takes the testing value and uses `t.Setenv` or
`t.Chdir`, which already panic in a parallel test; following plain
helpers would need the whole call graph and would report helpers that
other, sequential tests call safely.

## Near Misses

Not reported: changes that cannot run after `t.Parallel`, such as those
before it or after a branch that calls it and returns; tests that never
call it, even when a subtest does (the subtest is checked on its own);
benchmarks and helpers; reads such as `os.Getenv`; local variables; and
a target whose root is a call result, such as `*pick() = 5`. The
fixtures in `internal/rulecatalog/testing_subtests_test.go` pin each
case.

## False-Positive Boundary

`parallel-test-mutates-process-state` reports a change the testing
package itself forbids in parallel tests. It is a defect even when no
other test reads the same variable today: the change leaks into every
child process and every later test, and it is not restored. That makes
it soundly preventive. `parallel-test-assigns-package-variable` also
reports correct code: a write guarded by a mutex, or a variable only
this test touches.

## Preset

`parallel-test-mutates-process-state` is `suspicious`.
`parallel-test-assigns-package-variable` is `restriction`, because
guarded writes are correct and the rule does not recognize locks.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types, visit files, skip generated files and packages
with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

None. Whether to set the state before `t.Parallel` with `t.Setenv`, make
the test sequential, or pass the value to the code under test is a test
decision.

## Frequency, Cost, And Dogfood

A read-only run over the ten Go modules in the private application monorepo and
the 92 `~/Developer/golib` go-* module roots, test files included, reported
nothing for either rule. go-passkey's test package did not type-check in the
local checkout and was not analyzed. Our tests set environment and directory
state with `t.Setenv` and `t.Chdir`, which already forbid the mistake; the rules
guard direct `os` calls and globals that those helpers do not cover.

Each test function costs one walk of its body.

## Compatibility

Two new rules: one in `suspicious`, which the strict and pedantic
profiles enable, and one in the opt-in `restriction` preset. The default
preset is unchanged.
