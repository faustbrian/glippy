# Test OS Call Not T Method Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `test-os-call-not-t-method`, row B38: the [expert
guidance survey](go-expert-guidance-2026-12-04.md) row "`t.Setenv`,
`t.Chdir`, and `t.TempDir` or `t.ArtifactDir` over `os.Setenv`,
`os.Chdir`, and `os.MkdirTemp` in tests", from go-skills'
`cobra-viper/SKILL.md` ("Testing CLI Commands") and
`go/references/testing.md`. The survey counted 1 production and 27 test
calls; the sampled ones restored state by hand, and it judged the rule low
value.

## Existing Coverage

The suspicious rule `parallel-test-mutates-process-state` reports
`os.Setenv` and `os.Chdir` after `t.Parallel` and in a subtest of a
parallel test, where they race with other tests. It does not report the
calls in sequential tests or temporary directories. The usetesting linter
is not on the application floor.

## Contract

In a `_test.go` file, the rule reports calls of `os.Setenv`, `os.Chdir`,
`os.MkdirTemp` and `ioutil.TempDir` made where a named `*testing.T`,
`*testing.B`, `*testing.F` or `testing.TB` parameter is in scope, found
the way `test-context-not-t-context` finds it: calls inside cleanup
callbacks and fuzz targets are left alone. `os.Setenv` and `os.Chdir` are
not reported in a function, or a subtest of a function, that calls
`Parallel` on its testing parameter, because `t.Setenv` and `t.Chdir`
panic there. `os.MkdirTemp` and `ioutil.TempDir` are reported only when
the parent directory is the constant empty string, because `t.TempDir`
cannot choose the location. The message names the testing parameter's
method.

Positives with fixtures: all four calls in a test, a call inside a subtest
literal, a temporary directory after `t.Parallel`, a benchmark, and a
helper with a `testing.TB` parameter. Near misses with fixtures: a
temporary directory under an explicit parent, `os.Setenv` in a cleanup
callback, `os.Setenv` and `os.Chdir` after `t.Parallel`, `TestMain`,
functions without a testing parameter or with a blank one, a non-test
file, and a builtin call.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports 7 findings, all in golib tests: 3
`os.Chdir` calls restored by a `t.Cleanup` that changes back, 3
`os.MkdirTemp` calls removed by a `t.Cleanup` (they use a fixed name
prefix, which `t.TempDir` cannot keep), and 1 `os.Setenv` of a variable an
earlier `t.Setenv` in the same test restores. All restore the state by
hand, so all are correct code that matches; none is a defect. The
applications report none.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits files. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. The testing methods undo the change when the test ends, so a test
that already restores the state by hand would do it twice, and the restore
code has to be removed with judgment.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.

## Temporary Files And Directory, 2026-12-12

DEVELOP-7393 adds usetesting's default `os.CreateTemp("", ...)` check
and its opt-in `os.TempDir` check. In the same scope the rule now
reports `os.CreateTemp` and `ioutil.TempFile` whose directory argument
is the constant empty string, suggesting
`os.CreateTemp(t.TempDir(), pattern)`, and `os.TempDir()`, suggesting
`t.TempDir()`. The rule includes the opt-in check because it is itself
in the opt-in `restriction` preset; a test that needs the shared
directory, for example to compute where the code under test writes,
needs a reasoned suppression. `os.CreateTemp` with a directory, such as
one from `t.TempDir()`, is not reported. The same read-only run still
reports 7 calls, none of them the new ones.
