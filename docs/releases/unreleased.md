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
