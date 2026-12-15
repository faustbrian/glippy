# Parallel Subtests Without Parallel Parent Rule Admission, 2026-12-12

## Defect

Subtests that call `t.Parallel` pause until their parent's function
returns and then run in parallel only with each other, so a serial
parent still runs alone among the package's tests; a parent that calls
`t.Parallel` while none of its subtests do runs them in turn:

```go
func TestParse(t *testing.T) { // never parallel with the other tests
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
		})
	}
}
```

This is golangci-lint's tparallel check, one of the policy checks
DEVELOP-6751 ports; its companion paralleltest is
`missing-parallel-test`.

## Existing Coverage

No compiler, `go vet` or Staticcheck check looks at test parallelism.
`missing-parallel-test` reports tests and subtests without `t.Parallel`,
not a mismatch between a test and its subtests.
`defer-before-parallel-subtests` reports cleanup that runs before
parallel subtests start, tparallel's other check.

## Contract

The rule checks Test functions in `_test.go` files and the function
literals they pass directly to their own `t.Run`, counting calls on each
function's own testing parameter outside nested function literals, as
`missing-parallel-test` does. It reports a Test function whose subtests
call `t.Parallel` while it does not and calls neither `t.Setenv` nor
`t.Chdir`, which make `t.Parallel` panic, and, under
`parallel-parent-without-parallel-subtests`, one that calls `t.Parallel`
while none of its subtests does, unless a subtest is run by name or
passes its `t` to a parameter with a `Parallel` method, such as a helper
taking `*testing.T`, which may call it. An assertion library's
`TestingT` or `testing.TB` has no `Parallel` method, so passing `t` to
one does not silence the rule.

Unlike tparallel, the rule does not follow subtests passed by name, and
it does not report a serial parent that calls `t.Setenv`, where the fix
tparallel asks for panics. `cryptotest.SetGlobalRandom`, which also makes
`t.Parallel` panic, is not recognized.

## Near Misses

Fixtures cover a parallel test with parallel subtests, `t.Setenv` with a
parallel subtest, a parallel test that runs a named subtest beside a
serial literal, a subtest that passes `t` to a `*testing.T` helper and
to a variadic `...*testing.T` helper and to a helper called through a
named function type, a parallel test that runs a named subtest only on
another testing value, a test without subtests, and a helper that is not
a Test function. Positive fixtures cover a serial test with a parallel
subtest, a parallel test with serial and unnamed-parameter subtests, and
a subtest that passes `t` only to a `testing.TB` helper.

## False-Positive And False-Negative Boundaries

A reported test's own body and its subtests' bodies do not call
`t.Parallel` where the message says. A helper or method value may still
call it, and many parallel tests keep their subtests serial on purpose,
such as table tests that share a fixture. Subtests run by name, and
helpers taking `*testing.T`, called directly or through a named function
type, silence the rule; subtests below the first level are not checked.

## Preset, Tier And Fix

The rule joins `restriction`: the gap analysis proposed `pedantic`, but
its hits below are mostly deliberate serial subtests of parallel tests,
not defects to block CI on. It needs types, walks each Test function
once, skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions. No fix is offered,
because whether a test can run in parallel is a test decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 693 tests, 143 in the private
monorepo. 672 call `t.Parallel` with serial subtests, often table tests
sharing a fixture, such as go-adaptive-throttle's
`TestGoogleSREReferenceEquationBoundaries`; 21 have parallel subtests
under a serial test, such as go-identity's `TestGeneratedIDsRoundTrip`.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.
