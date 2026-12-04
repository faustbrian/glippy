# Test Failure Omits Value Rule Admission, 2026-12-04

## Defect

A test that fails because a slice, map, string, or channel is unexpectedly
non-empty usually needs the leftover contents to diagnose the failure:

```go
if len(backend.records) != 0 {
	t.Fatal("rejected protected write mutated the cache")
}
```

The failure says that something is left over but not what, so the first step
of every investigation is a rerun with extra logging. This is the Go form of
clippy's `assert_is_empty` (Rust 1.99, pedantic), which reports
`assert!(x.is_empty())` because the failure hides the asserted value. It was
ranked fourth in the
[clippy catch-up review](clippy-catch-up-2026-12-03.md) and is the
catch-up candidate with the most hits in our code.

## Existing Coverage

The compiler, `go vet`, and Staticcheck do not inspect test failure messages.
`testifylint` covers testify assertions only, and testify's own `Empty`
assertion already prints the value. No Glippy rule covers the standard
`testing` package form.

## Contract

The rule reports a direct `Error`, `Errorf`, `Fatal`, or `Fatalf` call from the
standard `testing` package (`*testing.T`, `*testing.B`, `*testing.F`, or
`testing.TB`) among the top-level statements of an `if` branch when:

- the condition is a direct built-in `len` comparison that is true exactly when
  the operand is non-empty: `len(x) != 0`, `len(x) > 0`, `len(x) >= 1`, or the
  mirrored `0 != len(x)`, `0 < len(x)`, and `1 <= len(x)`;
- the operand is built from identifiers, field selections, dereferences, and
  index expressions without calls, so the value can be printed as written; and
- no expression in the branch uses the operand's root variable, which would
  show the value or part of it.

The diagnostic range is the failure call, because that is where the value
belongs. One diagnostic is reported per branch.

## Near Misses

These do not report, and each has a fixture:

- the branch already uses the value or its root variable, for example
  `t.Fatalf("got %v", items)`, `t.Fatalf("%+v", got)` for `got.items`, or an
  earlier `t.Log(items)`;
- empty and count checks such as `len(x) == 0`, `len(x) > 1`, `len(x) != n`,
  `cap(x) != 0`, and impossible bounds;
- operands with calls, such as `len(load())`, `len(got.list())`, and
  `len(rows[pick()])`, and slice expressions, constants, and package-qualified
  variables;
- combined conditions such as `len(x) != 0 && ready`;
- `Skip`, `Log`, deferred failures, failures inside function literals, and
  look-alike methods on types outside the `testing` package.

## False-Positive Boundary

A value that must stay out of test output, such as a secret or a very large
structure, is a deliberate exception and needs a reasoned suppression. Custom
assertion helpers and assertion libraries are outside the contract.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the `len` built-in, field selections, and the
`testing` package methods. It runs on syntax nodes of kind `if-stmt` with
shared type information, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Choosing the message wording and the formatting verb is a
readability decision, and a mechanical `%v` could print an unreadable or
sensitive value.

## Frequency, Cost, And Dogfood

A syntactic prototype over the private application monorepo and the reusable
`go-*` modules found 68 matches in 60 files. Running the implemented rule on
two modules with complete type information reported 8 diagnostics: 5 in the
track application and 3 in `go-cache`. All 8 are failures for unexpected
leftover requests, records, identities, or targets whose contents would help
diagnose the failure. No false positive was found.

The rule inspects only `if` statements, does constant work per condition plus
one walk of the branch, and adds no package loading. The focused benchmark is
`BenchmarkTestFailureOmitsValuePackageAnalysis`.

## Compatibility

This is a new opt-in rule in the pedantic preset. It does not change the
default correctness preset or any existing rule, so it is a minor change under
the [compatibility policy](../compatibility-policy.md).
