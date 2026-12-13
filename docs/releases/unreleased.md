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
