# Glippy Unreleased Changes

Status: draft notes for the next release

## Target Matrix

A configured `[[analysis.targets]]` target now reads the effect facts of
functions in build-variant and cgo files, such as a `foo_windows.go`
helper that never returns, because its findings are labeled with the
target. To keep advice from one target from misleading another, every
control-flow and SSA rule now keeps a finding only when every target
that compiled its file reported it, unless the rule declares its
findings union-safe; `glippy explain <rule>` shows the merge. This
supersedes the v1.3.0 note that every rule other than the dead-code
rules and `unreachable-code` keeps the union. `nilness` keeps nil
dereferences as a union, and `http-response-body-not-closed` and
`exec-cmd-reused` are unions.

Upgrading can move findings between a matrix and the LSP or a run
without a matrix, which still ignore those facts. A suppression or
baseline entry for a finding that only the base analysis reports can
then be reported as unused under the matrix while the LSP still needs
it. Single-target runs without a matrix are unchanged.

## Standard Library Nil-Error Models

`nilness` now reads the nil-error relations that Glippy's standard
library models record, so it knows that `os.Open` returns a nil file
with every error and that `url.Parse`, `http.Client.Do`, `net.Dial`,
`sql.Open` and `DB.QueryContext` return a non-nil value beside a nil
error. A dereference that such a relation proves nil is reported, also
through a local helper that returns the modeled call's results.

An impossible or tautological nil comparison that a model helps decide,
such as `u == nil` after `url.Parse` returned a nil error, is correct
but defensive, so `nilness` no longer reports it. The new restriction
rule `defensive-nil-check` reports those comparisons; enable it by ID
in `[lint.rules]`. A comparison that analyzed source or a configured
`nil_error` contract decides on its own is still reported by `nilness`.
The native effect cache component becomes `native-effects-v72`, so
cached entries from earlier versions miss once and are rebuilt.

## Nil-Guarded Cleanup Callbacks

`resource-not-closed` now treats a test helper's result as managed when
its `Cleanup` callback closes the value on every path on which the value
may be non-nil, judged by a direct `value == nil` or `value != nil`
comparison, as in
`t.Cleanup(func() { if file != nil { file.Close() } })` or an early
`if file == nil { return }`. Callers of such a helper no longer report
the result. A close under any other condition, including a negated,
`switch` or `||` nil check, still leaves the result to its caller, and a
callback that closes only on a path proven nil, as in
`if file != nil { panic(err) }; file.Close()`, no longer manages it. The
native effect cache component becomes `native-effects-v74`, so cached
entries from earlier versions miss once and are rebuilt.

## Short-Circuit Closes

A close on the right of `&&` or `||` runs only when the left operand
does not decide the result, but a return, an assignment or a call
argument keeps the whole expression in one control-flow step. The leak
rules `http-response-body-not-closed`, `pgx-conn-not-released`,
`pgx-rows-not-closed`, `sql-transaction-not-committed`,
`sql-transaction-not-completed` and `statement-outside-transaction`, and
the parameter and receiver summaries they read, now treat such a close,
as in `return flag && f.Close() == nil`, as closing on only some paths,
so they can report values they missed before, and the use-after rules
can report less. A left operand that is the value's own nil guard,
`value == nil ||` or `value != nil &&`, still lets the close count, and
a callee there that may hand the value off still hands it off. The
native effect cache component becomes `native-effects-v75`, so cached
entries from earlier versions miss once and are rebuilt.

Receiver-copy groups and cleanup-managed results read the same closes
as conditional, so `_ = flag && c.Close() == nil` no longer discharges a
copy group, and `t.Cleanup(func() { _ = flag && f.Close() == nil })` no
longer manages a test helper's result, whose callers report it again.
The native effect cache component becomes `native-effects-v76`.

`http-response-body-not-closed` now reports the caller of a helper whose
body close sits on the right of `&&` or `||` in an assignment to the
blank identifier, as in `_ = flag && r.Body.Close() == nil`, because
the body stays open where `flag` is false. A helper that may pass that
value on, through a call, a return or a condition, as in
`return r.StatusCode != 200 && r.Body.Close() == nil`, takes over the
response instead, so its callers stay silent, and a left operand that
proves the response or its body nil, as in
`r != nil && r.Body != nil &&`, `nil != r &&` or `!(r == nil) &&`, still
lets the close count. A call after the close in the same assignment, or
a second such close in the helper, also takes over the response. A
caller that can learn the helper's condition, by rechecking it or from
a value the helper sets from it, is still reported where it skips the
close. The native effect cache component becomes
`native-effects-v77`.
