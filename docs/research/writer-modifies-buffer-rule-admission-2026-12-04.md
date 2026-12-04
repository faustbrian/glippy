# Writer Modifies Buffer Rule Admission, 2026-12-04

## Defect

`io.Writer` says `Write` must not modify the slice data, even temporarily.
The caller still owns the buffer, so writing to it or appending into its
spare capacity corrupts data the caller may reuse:

```go
func (w *lineWriter) Write(p []byte) (int, error) {
	p = append(p, '\n') // may write into the caller's array
	return w.out.Write(p)
}
```

Staticcheck reports this as SA1023. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks `Write` implementations.

## Contract

For a method named `Write` whose signature, ignoring the receiver and
type aliases, is `func([]byte) (int, error)`, the rule reports each store into
an element of the buffer parameter and each `append` whose first argument is
the parameter, at the index or call expression, as Staticcheck does on its
IR.

## Near Misses

These do not report, and each has a fixture: other signatures (a named
`[]byte` type, an extra parameter, other results), functions that are not
methods, methods with other names, reads of the buffer, and changes to a
copy.

## Parity With Staticcheck

On Staticcheck's SA1023 fixtures the rule reports exactly Staticcheck's
positives.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The misuse is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on SSA, which resolves element stores and appends to the parameter. It skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Copying the data needs a buffer the writer owns.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkMisusedAPIRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
