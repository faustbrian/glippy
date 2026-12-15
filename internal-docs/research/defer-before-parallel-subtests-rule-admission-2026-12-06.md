# Defer Before Parallel Subtests Rule Admission, 2026-12-06

This record admits `defer-before-parallel-subtests`, candidate 2 of
DEVELOP-6625.

## Defect

The testing package documents that
[`T.Parallel`](https://pkg.go.dev/testing#T.Parallel) "signals that this
test is to be run in parallel with (and only with) other parallel
tests": the subtest pauses until its parent's test function has
returned, and `Run` then waits for it. Deferred calls in the parent run
when that function returns, so they run before any parallel subtest
starts:

```go
db := openDB(t)
defer db.Close() // runs before the subtests below
for _, tc := range cases {
	t.Run(tc.name, func(t *testing.T) {
		t.Parallel()
		check(t, db, tc) // uses a closed database
	})
}
```

The subtests then fail on a closed resource, or pass without testing
what they claim. [`T.Cleanup`](https://pkg.go.dev/testing#T.Cleanup)
functions run after the test and all its subtests complete, which is
what such code needs.

## Existing Coverage

No glippy rule or go vet analyzer orders defers against parallel
subtests.

## Contract

In a `_test.go` file, for each function or function literal with a
`*testing.T` or `*testing.B` parameter, the rule finds its parallel
subtests: function literals passed directly to `Run` on that parameter
whose bodies call `Parallel` on their own parameter outside nested
function literals. It collects the local variables and parameters of the
enclosing function, other than testing values, that those literals use.
It reports a `defer` of the same function body whose call uses one of
them outside the arguments of a logging call, or whose deferred function
is a variable declared together with one of them by a single
multi-result call, as `ctx, cancel := context.WithCancel(...)` declares
`cancel` with the `ctx` the subtests use, in a `:=` assignment or a
`var` specification with one value. Names declared together from
separate values, as in `name, db := "users", open(t)`, are unrelated and
do not link, and neither do error variables. Deferred methods of package
`sync` values, such as `mu.Unlock`, are skipped, and so are uses inside
the arguments of a logging call: an `fmt` `Print` or `Fprint` function,
a `log` or `log/slog` function or logger method, or a testing `Log` or
`Logf` method, which only read the value.

A value released through a different value from the same call is missed
when the deferred function is not itself that value, as in `r, w :=
io.Pipe()` with `defer w.Close()` while the subtests read `r`. Linking
every value of a multi-result call would also link unrelated results, so
this stays a known limitation. A shared value formatted into the
deferred call's argument, as in `defer
os.RemoveAll(fmt.Sprintf("%s/out", dir))`, is still reported; only
`Print` and `Fprint` calls count as logging.

## Near Misses

Not reported: a defer that touches nothing the subtests use; a deferred
`Unlock`; a deferred call on the testing value itself; an `f, err :=`
pair where the subtests use only `err`; names declared together from
separate values; a deferred call that only logs a shared value; subtests
that do not call `Parallel`, or call it inside a nested literal;
subtests run inside a group `Run`, which waits for them; `t.Cleanup`; a
subtest started on the parent's parameter from inside another subtest; a
literal with an unnamed parameter; and a lookalike `Parallel` method.
The fixtures in `internal/rulecatalog/testing_subtests_test.go` pin each
case.

## False-Positive Boundary

Every report is a deferred call that runs, before the parallel subtests,
on a value those subtests use. The reported call is a defect unless it
leaves the shared value usable. The usable cases found in practice,
locks and logging, are skipped. A broader form, reporting every defer
next to parallel subtests, was considered and declined: a defer that
touches nothing the subtests use is correct, and reporting correct code
is not allowed in any preset.

## Preset

`suspicious`. Both hits in the dogfood run below are real defects.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types, visits files, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. A deferred call's arguments are evaluated at the `defer`
statement, while a `t.Cleanup` closure reads them when it runs, and
cleanups run in their own last-in, first-out order after all deferred
calls, so a mechanical rewrite can change which value is released and
the order of teardown.

## Frequency, Cost, And Dogfood

A read-only run over the ten Go modules in the private application monorepo and
the 92 `~/Developer/golib` go-* module roots, test files included, reported two
defers, both real defects, filed under the area defect parents:

- `internal/.../application/planner_test.go:125` in application A defers
  `command.Input.Destroy()`, which wipes the credential material of the command
  its three parallel subtests plan with (DEVELOP-6657).
- `internal/.../infrastructure/.../client_test.go:421` in application B, a
  carrier adapter test, closes the HTTP client its parallel subtests pass to
  `NewClient` (DEVELOP-6658).

go-passkey's test package did not type-check in the local checkout and
was not analyzed.

Each function costs one walk of its body and of each parallel subtest.

## Compatibility

A new rule in `suspicious`, which the strict and pedantic profiles
enable. The default preset is unchanged.
