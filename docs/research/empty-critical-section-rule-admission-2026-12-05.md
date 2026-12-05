# Empty Critical Section Rule Admission, 2026-12-05

## Defect

`mu.Lock()` followed directly by `mu.Unlock()` protects nothing. It is almost
always a typo for `mu.Lock()` followed by `defer mu.Unlock()`, which leaves the
code after it unprotected.

Staticcheck reports this as SA2001. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

No Glippy rule reports it. `lock-not-released` and `unlock-without-lock` track
lock state and accept a balanced empty pair, and the go-analysis
`lifecycle/lock-across-call` policy rule names SA2001 as the authority for
this case.

## Contract

In any block statement, the rule reports a statement that calls `Unlock` (or
`RUnlock`) directly after a statement that calls `Lock` (or `RLock`) through a
selector whose operand has the same source text. Both must be methods or
package functions without parameters or results, whatever the receiver type,
so `sync.Mutex`, `sync.RWMutex`, embedded mutexes and `sync.Locker` values all
count. The report is on the unlock statement. Statements directly in a case or
select clause are not checked, as in Staticcheck.

## Near Misses

These do not report, and each has a fixture: a statement between the two
calls, even an empty one; different receivers, including composite literals
that differ only inside their braces; `RLock` followed by `Unlock`; `Unlock`
before `Lock`; a parenthesized method value `(a.Lock)()`; calls through
function-valued fields named `Lock` and `Unlock`; a receive statement; a
`Lock` method with a parameter; and a `Lock` method that returns a value.

## Parity With Staticcheck

On Staticcheck's SA2001 fixture the rule reports exactly Staticcheck's nine
lines. Staticcheck compares receivers as printed by its formatter, while the
rule compares their source text, so receivers that differ only in spacing or
comments are not reported. Staticcheck skips the standard library's `sync_test` package, whose
tests use empty critical sections on purpose; Glippy never analyzes the
standard library's tests, so it has no such exception.

## Preset

The rule joins the `suspicious` preset with the categories named below. Adding
a rule to the default preset is an adoption-affecting change under the
compatibility policy, so like the other Staticcheck ports it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable, and can be
promoted in a separate, announced change.

Categories: correctness and suspicious.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to resolve the methods. It visits block
statements, skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

None. Whether to defer the unlock or to move work between the calls is a
program decision, and an intentional empty section needs a comment instead.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
Each block costs one pass over its statements. The focused benchmark is the shared package analysis benchmark of the rule catalog tests.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
