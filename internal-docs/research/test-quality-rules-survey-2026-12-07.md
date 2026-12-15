# Test Quality Rules Survey, 2026-12-07

## Goal

Find rules Glippy could add to catch low-value tests: tests that look
thorough and pass but do not check anything. Coding agents write them
often. The simplest form is a check that cannot fail:

```go
a := 5
if a != 5 {
	t.Fatal("a changed")
}
```

This survey covers the whole family: assertion-free tests, tautological
assertions, expected values that are never compared, failures that end a
test as a pass, and assertion helpers that cannot fail. It lists prior art,
derives Go candidates, records existing coverage, measures the strongest
candidates on real code, and proposes an implementation order. It
implements nothing; each admitted candidate still needs its own admission
record under the [roadmap's admission bar](../../docs/rule-roadmap.md#admission-evidence).

Presets follow the current policy: a rule whose claim is always true but
whose findings are often deliberate goes in the opt-in `restriction` preset;
a rule is rejected only when it is unsound or its claim is false for correct
code.

## Existing Glippy Coverage

These rules already cover part of the family and are not proposed again:

| Shape | Rule |
| --- | --- |
| `Fatal`, `FailNow` or `Skip` from a goroutine | `testing-goroutine-call`, `goroutine-test-termination` |
| A subtest stopping its parent | `subtest-stops-parent`, `subtest-uses-parent-test` |
| `time.Sleep` as synchronization | `sleep-in-test` |
| The same expression on both sides of a comparison | `identical-operands` (SA4000), when test files are linted |
| Comparisons decided by a value's range | `tautological-comparison`, `impossible-comparison` |
| Malformed test, benchmark and fuzz signatures | `invalid-test-signature` |
| Helpers that fail without `t.Helper()` | `missing-test-helper-call` |
| Failure messages without the unexpected value | `test-failure-omits-value` |
| `b.N` misuse | `benchmark-n-assignment`, `benchmark-n-in-loop` |
| Assertion libraries and `reflect.DeepEqual` | `assertion-library-import`, `reflect-deep-equal-in-test` |
| Process state in parallel tests | `parallel-test-mutates-process-state`, `parallel-test-assigns-package-variable` |
| `os` calls with a `t` method equivalent | `test-os-call-not-t-method`, `test-context-not-t-context` |
| A source file without a test file | `test-pairing` |
| Discarded errors and pure results | `discarded-error`, `blank-error-discard`, `discarded-pure-result`, `unused-result` |

None of them asks whether a test can fail at all, whether an expected value
is ever compared, or whether an assertion's condition is decided before the
test runs.

## Prior Art

### Go

- `go vet` `tests` reports malformed `Test`, `Benchmark` and `Example`
  names and examples that refer to missing identifiers; a lower-case
  letter after `Test` means the test never runs
  ([analyzer](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/tests)).
  `testinggoroutine` reports `Fatal` from goroutines. Neither looks at what
  a test body checks.
- Staticcheck: SA2002 (`FailNow` in a goroutine), SA3000 (`os.Exit` in
  `TestMain`), SA3001 (assigning `b.N`), SA4000 (identical operands) and
  SA4017 (discarded pure result). All are ported or covered, see the
  [Staticcheck port table](../../docs/rule-roadmap.md).
- testifylint's `useless-assert` reports testify assertions that cannot
  fail, such as constant `True` and `False` arguments and identical
  expected and actual values; its other checkers fix argument order and
  assertion choice ([testifylint](https://pkg.go.dev/github.com/Antonboom/testifylint)).
- thelper (`t.Helper` placement), tparallel and paralleltest (`t.Parallel`
  use) and usetesting (`os` calls with `t` equivalents) police test
  hygiene, not test strength. Their Glippy counterparts are listed above.
- golangci-lint's `testableexamples` reports `Example` functions without an
  `// Output:` comment, which `go test` compiles but never runs
  ([testableexamples](https://pkg.go.dev/github.com/maratori/testableexamples),
  [Go blog](https://go.dev/blog/examples)).
- gocritic (`dupArg`, `dupSubExpr`, `badCond`) and revive have no rule
  aimed at test bodies; their comparison rules overlap
  `identical-operands`. gotestsum reports packages with no tests but does
  not analyze test bodies.

### Other ecosystems

- eslint-plugin-jest and its Vitest port: `expect-expect` (a test with no
  assertion), `no-conditional-expect` (an `expect` only reached inside an
  `if` or `catch`, so the test can pass without checking anything),
  `valid-expect` (an `expect()` with no matcher asserts nothing),
  `no-standalone-expect` and `no-identical-title`
  ([rules](https://github.com/jest-community/eslint-plugin-jest/blob/main/docs/rules/no-conditional-expect.md)).
- PHPUnit marks a test that performs no assertion and sets no mock
  expectation as risky, on by default through
  `beStrictAboutTestsThatDoNotTestAnything`; mock expectations count as
  assertions ([risky tests](https://docs.phpunit.de/en/12.5/risky-tests.html)).
  Pest inherits the check.
- pytest warns when a test returns a value instead of asserting
  (`PytestReturnNotNoneWarning`, a common beginner mistake that never
  fails). Ruff and Pyflakes report `assert (x, "msg")`, a non-empty tuple
  that is always true ([F631](https://docs.astral.sh/ruff/rules/assert-tuple)).
- Clippy's `assertions_on_constants` reports `assert!(true)` and
  assertions on constant expressions, and `eq_op` reports `x == x`; current
  `eq_op` skips test functions
  ([assertions_on_constants](https://rust.googlesource.com/rust-clippy/+/refs/heads/beta/clippy_lints/src/assertions_on_constants.rs),
  [eq_op](https://rust.googlesource.com/rust-clippy/+/refs/heads/beta/clippy_lints/src/operators/eq_op.rs)).

### Mutation testing

Go mutation tools such as gremlins and go-mutesting report surviving
mutants; the research on pseudo-tested methods names the static shapes
behind most survivors: code that tests execute but whose removal fails no
test ([Niedermayr et al. 2016](https://arxiv.org/pdf/1611.07163.pdf),
[Descartes](https://arxiv.org/pdf/1811.03045)). Three of those shapes are
visible without running mutants:

1. A test with no failure path: every mutant in the code it executes
   survives. Candidate 1.
2. A computed result that is discarded or an expected value that is never
   compared: mutants that change the result survive. Candidates 1 and 3.
3. A condition decided before the test runs: the assertion survives every
   mutant. Candidate 2.

Survivors caused by weak oracles, such as checking `err == nil` but not the
result, or checking only one field, are not visible statically; whether the
oracle is strong enough is a judgement about the specification.

## Method

A throwaway syntax-only prototype, kept outside the Glippy tree, walked
every `_test.go` file outside `testdata` and `vendor` directories and
skipped generated files. It does not load types, so it matches the testing
types and helper names by spelling; every count below is an upper bound for
a typed rule, and the samples record where the prototype over-reports.

| Corpus | Test files | `Test` functions | Subtests | Case tables | Examples | Helpers |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| The Golib modules | 8,324 | 30,830 | 8,595 | 1,945 | 417 | 1,259 |
| The external application codebase | 2,695 | 13,786 | 4,516 | 981 | 0 | 713 |

Hits were classified as a real defect (the test misses what its name or
data claims to check), a low-value test (correct but checks little), or a
false positive (the test does check, or the shape is deliberate and
documented).

## Candidates

### 1. `never-failing-test`

A `Test` function or `t.Run` subtest body with no path to a failure: it
calls no `Error`, `Errorf`, `Fatal`, `Fatalf`, `Fail` or `FailNow`, does not
panic, never passes the testing value to another function, an assertion
library, a mock controller or a suite runner, does not run a subtest whose
body is declared elsewhere, and calls no local closure that can fail.

```go
func TestCancellationPropagates(t *testing.T) {
	for failAt := 1; failAt <= 30; failAt++ {
		ctx := &stagedCancellation{failAt: failAt}
		_, _ = value.Mul(ctx, rate) // result and error both discarded
	}
}
```

- Soundness: the claim "no testing-API failure is reachable" is exact for
  the body. Correct tests still match when their oracle sits outside the
  testing API: the race detector, a panic, a hang caught by the test
  timeout, or compile-time checks written inside a test body.
- Tier: types for the testing types and callees; following local closures
  is cheaper on SSA.
- Preset: `restriction`.
- Coverage: none in Glippy, Staticcheck or `go vet`; PHPUnit risky tests
  and jest `expect-expect` are the models.
- Hits: 32 tests and 1 subtest in Golib, 13 tests in the external
  application codebase.

Golib classification:

- 3 real defects, where the name promises a check that is missing:
  go-money's `TestCancellationPropagatesFromEveryBoundedArithmeticStage`
  discards every result and error, and go-queue's
  `TestRedisReclaimLoopReportsErrorsAndPreservesClaimedWorkOnStop` and
  `TestFetchTaskHandlesReadErrors` assert neither the reported errors nor
  the preserved work.
- 17 compile-time contract tests: `var _ Interface = (*Type)(nil)` or
  `_ = pkg.Func` inside a test body, which compiles to an empty test. The
  check is real but belongs at package level, where it needs no test.
- 10 low-value smoke tests that only show the code does not panic or hang:
  two analyzer tests duplicated across glippy and go-analysis, coverage
  padding in go-json-schema, go-wsdl and go-circuit-breaker, and no-op
  receivers in go-kafka and go-retry.
- 3 deliberate out-of-band oracles: a race-detector test in go-settings, a
  benchmark environment log in glippy, and a `main()` wrapper subtest in
  go-analysis.

In the external application codebase 11 hits are compile-time contract tests
in applications A and B, and 2 run a command's `main()` as a smoke test.

Two prototype false-positive classes were fixed before counting: subtests
run through a named function (`t.Run("x", testX)`) and assertions inside a
local closure the test calls. A typed rule handles both through callee
resolution.

The rule should report a compile-only body with its own message, "move the
compile-time assertion to package level", because the fix differs from
adding an assertion.

### 2. `tautological-test-assertion`

A failure branch guarded by a comparison decided before the test runs:
both operands constant, or an operand that is a local variable whose only
reaching definition is a constant, as in the opening example; plus testify
calls whose expected and actual arguments are constants or the same
expression, and `assert.True(t, true)`.

- Soundness: sound when the reaching definition comes from SSA. The
  prototype's four syntax hits were all false positives: the variable was
  reset to a literal and then written by a closure the code under test
  called. SSA sees the closure's store; a syntax rule cannot.
- Tier: SSA, for the reaching constant.
- Preset: `suspicious`.
- Coverage: `identical-operands` covers `got != got` when tests are linted;
  nothing covers a just-assigned literal or testify's `useless-assert`
  shapes.
- Hits: 0 in both corpora after excluding captured and address-taken
  variables; 0 testify shapes, since both corpora rarely use testify.

### 3. `unread-test-case-field`

A field of a case table's struct, declared in the test function, that the
function never reads, while the case value never escapes whole to a helper.

```go
tests := []struct {
	method Method
	want   string // set in every row, never compared
}{ ... }
```

- Soundness: sound with field objects from type information; the written
  data has no effect. The prototype matched field names only.
- Tier: types.
- Preset: `suspicious`.
- Coverage: `write-only-state` covers unexported struct fields and package
  variables, not fields of a function-local anonymous struct.
- Hits: 3 in Golib, 2 in the external application codebase.

Both private hits are real defects. In application C a `want` field holds
the expected outcome of every row and is never compared; the assertion
below the loop checks hard-coded indexes and misses one row's outcome. In
application B every row carries an `assert func(*testing.T)` that is never
called, so the per-case assertions never run. The Golib hits are dead data,
a flag that no row sets in go-openrpc and an unread `name` in two semver
tests, and are low-value rather than wrong.

### 4. `error-path-silent-pass`

A test, subtest or test loop that handles a non-nil error only by
returning, continuing or logging, so the error ends the test, or skips the
case, as a pass.

```go
command, err := identity.NewFeatureCommand(spec)
if err != nil {
	return // a constructor rejection passes the case
}
```

- Soundness: the claim "this error passes silently" is exact, but most
  hits are deliberate: a case is accepted when either of two layers
  rejects the input, or a best-effort cleanup failure is logged.
- Tier: types.
- Preset: `restriction`.
- Coverage: none; `swallowed-error` covers `return nil` from a function
  that found an error, not tests.
- Hits: 42 returns or continues and 1 log in Golib, 12 returns in the
  external application codebase. Ten sampled returns were all deliberate
  "either layer rejects" or "skip unparseable mutation" cases; the log was
  a documented best-effort cleanup. `t.Skip` on an error, 9 hits, is an
  explicit outcome and is not reported.

### 5. `example-without-output`

An `Example` function without an `// Output:` or `// Unordered output:`
comment: `go test` compiles it and never runs it.

- Soundness: exact; compile-only examples are a documented Go choice for
  code that needs a live service.
- Tier: syntax.
- Preset: `restriction`.
- Coverage: golangci-lint `testableexamples`.
- Hits: 32 of 417 examples in Golib, in go-kafka, go-event-sourcing,
  go-identity, go-prompts, go-rabbitmq-streams, go-queue and
  go-identifier; none in the external application codebase. The four
  sampled were deliberate: they connect to a broker.

### 6. `non-failing-assertion-helper`

A test helper named like an assertion, `assert`, `require`, `must`,
`check`, `expect` or `verify` followed by an upper-case letter, with a
testing parameter, whose body cannot fail by the same test as candidate 1.

- Soundness: sound; a helper named as an assertion that cannot fail is
  either a defect or misnamed.
- Tier: types; it reuses candidate 1's failure analysis.
- Preset: `suspicious`.
- Coverage: `missing-test-helper-call` uses the same name pattern for a
  different defect.
- Hits: 0 of 1,972 such helpers.

### 7. `duplicate-subtest-name`

Two rows of a case table whose subtest names, the exact field passed to
`t.Run`, are the same literal. The testing package appends `#01` to the
second, so a failure no longer names its case and `-run` selects both.

- Soundness: sound when the field is passed to `t.Run` unchanged. A first
  prototype that matched any `name` field reported 77 false positives in
  go-xsd and go-barcode, whose `name` is a data type joined with another
  field before `t.Run`.
- Tier: types.
- Preset: `suspicious`.
- Coverage: none in Go; jest `no-identical-title` is the model. Map-keyed
  tables cannot repeat a constant key, so only slices and arrays matter.
- Hits: 0 in both corpora.

### 8. `single-case-table`

A case table with one row ranged over by a loop.

- Soundness: the claim is exact, but a one-row table is correct and often
  grows later.
- Tier: syntax.
- Preset: `restriction`.
- Hits: 4 in Golib, in go-identity and go-event-sourcing; 0 in the external
  application codebase. All four are low-value, none a defect.

### 9. `test-never-reaches-package`

A test that never calls code declared in the non-test files of the package
under test, only literals, test doubles and standard library calls.

- Soundness: needs a call graph through test helpers and fixtures. The
  syntax proxy reported 1,646 Golib and 470 private tests, dominated by
  tests that reach the package through helpers or from external test
  packages; it cannot be measured without a typed call graph.
- Tier: SSA with a call graph.
- Preset: `restriction`.
- Hits: not measured.

### 10. `unconditionally-skipped-test`

A test whose first statement, after an optional `t.Parallel()`, is an
unconditional `t.Skip`, `t.Skipf` or `t.SkipNow`: it never runs.

- Soundness: exact; a deliberate quarantine still deserves a suppression
  that says why.
- Tier: types.
- Preset: `restriction`.
- Hits: 0 in both corpora.

### Rejected

- **Assertion inside a loop over a result** (jest's
  `no-conditional-expect` in Go form): 327 Golib and 28 private hits, 111
  and 8 after narrowing to a loop of pure assertions over a call result.
  Nine narrowed samples were all correct: negative checks such as "no
  selected rule has this ID", which are right for an empty result, and
  setup loops over migrations. Whether the collection may be empty is
  exactly what a static rule cannot know, so the rule would report correct
  code. Every Go assertion is an `if`, so jest's form has no direct analog.
- **A test that checks only `err` and ignores the result**: `_, err :=` on
  the success path is common setup before the real assertion; the rule
  would report correct code. Candidate 1 already catches the case where
  nothing at all is checked.
- **A mock that asserts its own return value**: Go test doubles are
  ordinary types, so no sound syntax or type signal identifies one.
- **An assertion in a deferred closure**: deferred assertions run and are
  valid. A closure that is declared and never called is a compile error,
  and a closure stored in a case field and never called is candidate 3.
- **A blank assignment of a test value** (`_ = got`): 30 Golib and 3
  private hits, mostly fixture values kept alive or compile-time type
  checks. Where nothing else is checked, candidate 1 reports the test.

## Summary

| # | Candidate | Preset | Tier | Golib hits | Private hits | Verdict |
| --- | --- | --- | --- | ---: | ---: | --- |
| 1 | `never-failing-test` | restriction | types | 33 | 13 | sound claim; 3 real defects, 28 compile-only, 10 smoke |
| 2 | `tautological-test-assertion` | suspicious | SSA | 0 | 0 | sound with SSA; syntax form unsound |
| 3 | `unread-test-case-field` | suspicious | types | 3 | 2 | sound; 2 real defects |
| 4 | `error-path-silent-pass` | restriction | types | 43 | 12 | sound claim; sampled hits deliberate |
| 5 | `example-without-output` | restriction | syntax | 32 | 0 | exact; sampled hits deliberate |
| 6 | `non-failing-assertion-helper` | suspicious | types | 0 | 0 | sound |
| 7 | `duplicate-subtest-name` | suspicious | types | 0 | 0 | sound when the field feeds `t.Run` |
| 8 | `single-case-table` | restriction | syntax | 4 | 0 | exact; low value |
| 9 | `test-never-reaches-package` | restriction | SSA | not measured | not measured | needs a call graph |
| 10 | `unconditionally-skipped-test` | restriction | types | 0 | 0 | exact |
| | Loop-only assertion | | | 327 | 28 | rejected: reports correct code |
| | `err`-only check | | | | | rejected: reports correct code |
| | Self-asserting mock | | | | | rejected: no sound signal |

## Proposed Order

1. Candidates 1, 6 and 10 share one "can this test fail" analysis and
   should land together; candidate 1 has the only real defects found in
   the public corpus.
2. Candidate 3 is independent, cheap with field objects, and found real
   defects in the private corpus.
3. Candidates 2 and 7 are sound `suspicious` rules with no current hits;
   they guard against the shapes coding agents produce.
4. Candidates 4, 5 and 8 are small `restriction` rules.
5. Candidate 9 waits for a typed call graph.
