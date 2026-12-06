# Redundant Slice Length Rule Admission, 2026-12-06

## Decision

Admit `redundant-slice-length` to the `style` preset at warning severity,
with a safe fix. It ports Staticcheck's S1010. The parity table had left
S1010 out of scope because gofmt -s and gopls rewrite it, but another tool
covering a check is not a reason to leave it out of Glippy.

## Defect And Sources

The Go specification says a missing high index of a slice expression
defaults to the length of the sliced operand, so `s[a:len(s)]` and `s[a:]`
are the same. Staticcheck v0.8.2 (`simple/s1010`) reports a two-index
slice expression whose operand is an identifier and whose high index is a
call of the `len` builtin with that same object, with the message "should
omit second index in slice, s[a:len(s)] is identical to s[a:]", and offers
a fix that deletes the high index. gofmt's `-s` flag makes the same
rewrite.

## Contract

The rule visits slice expressions on the types tier. It reports a slice
expression without a third index whose operand is an identifier and whose
high index is a call of the predeclared `len`, not a shadowing function,
with one argument that is an identifier for the same object. Parentheses
around the operand, the high index, `len` and its argument are ignored, as
in Staticcheck. The report
covers the high index. The safe fix `remove-slice-length` deletes it and is
withheld when that would remove a comment.

## Fixture

`internal/rulecatalog/staticcheck_sa1027_sa4028_s1010_test.go` reports
Staticcheck's fixture (an array) and a slice and a string with a low
index, a parenthesized operand and a parenthesized high index, and checks
the fixed source. Near misses are a different variable, a field selector, a
three-index slice, `len(s)-1`, `cap(s)`, a shadowing `len` from
Staticcheck's fixture, and a method call. A comment inside the high index withholds the fix, and one
before it keeps it.

## False-Positive Boundary

Every report is a high index whose removal leaves the expression
unchanged, so the fix is safe. The rule reports nothing that is wrong; it
is a simplification.

## Hit Run

A read-only run over the Go modules under `~/Developer/mono/apps` and the
local `~/Developer/golib` `go-*` modules on 2026-12-06 reported nothing. It covered the 10 Go modules under
`~/Developer/mono/apps` at `ae64a43e27` and 253 local `~/Developer/golib`
module directories, including nested modules. Eight golib module
directories had packages that failed to load from their local checkouts,
such as go-passkey and some go-identity submodules on stale branches;
their other packages were analysed. The rule is preventive.

## Preset

A simplification, so `style`, with the other ported S1 checks such as
`redundant-make-argument` (S1019). The `style` preset is opt-in and enabled
by the strict and pedantic profiles.

## Compatibility

A new rule in the opt-in `style` preset. Default output does not change. It
ships in a minor release.

## Cost

Constant work per slice expression.
