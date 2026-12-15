# Missing Test Helper Call Rule Admission, 2026-12-07

## Candidate

DEVELOP-6714 admits the survey candidates that were dropped for noise,
zero hits, low value or conflicting sources as opt-in restriction rules.
This record admits `missing-test-helper-call`, row B35 of that work: the
[expert guidance survey](go-expert-guidance-2026-12-04.md) row "Test
helpers call `t.Helper()`", from go-skills' `go/references/testing.md`
("Meaningful Helpers"). The survey measured 7 production and 151 test
functions that take a testing value, report failures and never call
`Helper`, and found that most were delegated test bodies, where `Helper`
would hide the failing line. Limited to helper names, it found 1
production function and none in tests, and did not shortlist the narrow
form.

## Existing Coverage

None. The thelper linter is not on the application floor, and no Glippy
rule looks at `Helper`.

## Contract

The rule reports a function declaration, or method, whose name starts with
`assert`, `require`, `must`, `check`, `expect` or `verify`, in any letter
case, followed by an upper-case letter or nothing; that has a parameter of
type `*testing.T`, `*testing.B`, `*testing.F` or `testing.TB`; whose body
calls `Error`, `Errorf`, `Fail`, `FailNow`, `Fatal` or `Fatalf` on that
parameter, nested function literals included; and that never calls
`Helper` on it. Test, benchmark, fuzz and example functions never match
the prefixes. The finding underlines the function name. Files of any name
are checked, so helpers in a `testutil` package are covered.

Positives with fixtures: `*testing.T`, `testing.TB`, `*testing.B` and
`*testing.F` parameters, a failure inside a function literal, the bare
name `Assert`, a method, and an exported helper in a non-test file. Near
misses with fixtures: a helper that calls `Helper`, one that only logs, a
non-helper name, `assertion` (the prefix is part of a longer word), a
subtest literal that fails through its own `t`, unnamed and blank
parameters, a function without a testing parameter, and `Test`,
`Benchmark` and `Fuzz` functions.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers, test
files included, in which one golib module did not load because of a type
error in its own tests, reports 1 finding, in an application's integration
test: an `assert`-named function that runs a whole scenario and reports
its failures through `t`. It matches the contract; whether `Helper` is
right for a helper that large is the judgment the survey describes, so the
finding is correct code that matches, not a defect. golib reports none.

## Presets

The findings are correct code that matches the pattern, and the pattern
has legitimate uses, so the rule goes to the opt-in restriction preset,
where a codebase that wants the guidance enables it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and visits function declarations. It skips generated
files and packages with type errors, supports Go 1.25 and later, and
honors ordinary suppressions.

## Fix

`add-helper-call` inserts `t.Helper()`, with the parameter's name, as the
first statement, ending it with a newline when the body sits on the
brace's line so the result still parses. It is a suggestion: it changes
the line failure messages name, which is its purpose, and nothing the test
does.

## Compatibility

The rule is a new opt-in rule. It changes no profile, so this is a minor
change.

## Any Helper Name, 2026-12-12

DEVELOP-7391 widens the rule toward thelper's scope and supersedes the
name-prefix contract above as the default. The rule now checks every
function or method with a testing parameter that reports a failure
through it, unless it is a test entry point that go test runs, a
top-level Test, Benchmark or Fuzz function, or an Example function
without parameters, in a _test.go file, or a named subtest body: a
function passed by name to t.Run, b.Run, f.Fuzz or synctest.Test and
never called directly, which thelper also skips. The new
`prefixed-names-only` option restores the six name prefixes.

Differences from thelper: a failure through the parameter is still
required and a Helper call anywhere counts; methods, functions outside
test files and names such as `Testing` are checked, following go test
rather than thelper's name match; Helper-first and the parameter's name
and position are DEVELOP-7392.

New fixtures cover `runCase` and `assertion`, a method `TestLike`,
`Testing`, an `Example_helper` with a parameter and a `TestServer`
helper in a non-test file, all reported, named t.Run, b.Run and f.Fuzz
bodies, not reported, and a named body also called directly, reported,
plus `prefixed-names-only`.

The same read-only run reports 18 functions, 5 in the private monorepo,
up from 1, mostly delegated test bodies such as `testTimeParsing`, which
a table test runs as a subtest body through a table field, a hand-off
the rule does not follow, and where Helper moves a failure's line to the
caller; the rule stays in `restriction`, and codebases that keep
delegated bodies can set `prefixed-names-only`.