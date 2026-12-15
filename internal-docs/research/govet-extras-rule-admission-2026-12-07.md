# Govet Extras Rule Admission, 2026-12-07

## Decision

Admit two golang.org/x/tools analyzers that golangci-lint's `govet` runs
with `enable-all` but plain `go vet` does not, as adapted rules:

- `deep-equal-errors` (`correctness`) adapts `deepequalerrors`;
- `reflect-value-compare` (`correctness`) adapts `reflectvaluecompare`.

A project that replaces golangci-lint's `govet` with Glippy otherwise loses
these checks. Part of DEVELOP-6744.

A third, `httpmux`, is not admitted. It reports Go 1.22 ServeMux patterns
only in modules whose go directive is older than 1.22, and Glippy analyzes
nothing older than Go 1.25, so the analyzer can never run under Glippy and
dropping govet loses nothing. A catalog test now checks that every rule's
Go version range overlaps the versions Glippy analyzes.

## Boundary

Each rule runs the upstream analyzer pinned by Glippy's golang.org/x/tools
version unchanged, through the shared typed adapter, and reports its message
verbatim:

- `deep-equal-errors` reports `reflect.DeepEqual(a, b)` when both arguments
  contain an error, directly or inside a pointer, slice, array, map or struct
  field. Comparing errors with `reflect.DeepEqual` compares their dynamic
  types and unexported fields, so equal failures compare unequal; `errors.Is`
  and `errors.As` are the replacements.
- `reflect-value-compare` reports `==`, `!=` and `reflect.DeepEqual` on
  `reflect.Value`, except against the zero `reflect.Value{}`. Those compare
  the Value's internals, not the value it holds.

Both are `correctness`, because a comparison of either is wrong whatever the
values.

## Fixtures

Each rule's fixture reproduces the upstream golang.org/x/tools testdata for
its analyzer, positives and near misses alike:

- `deep-equal-errors`: nine reported comparisons, including an error inside a
  struct, an array, a map key or value and `*os.PathError`; near misses
  compare two integers, an integer with an error, and a type that implements
  error without holding one. In a `_test.go` file, a call that passes an
  error directly is reported and one that compares whole values with error
  fields inside is not; the test checks that the test file was analyzed.
- `reflect-value-compare`: `==`, `!=` and `DeepEqual` against another Value
  or an interface are reported; comparisons with `reflect.Value{}` and
  between two interfaces are not.

## Frequency And Classification

A read-only run of `glippy check -W deep-equal-errors,reflect-value-compare
--reporter=short ./...` over the external application codebase's applications and the
reusable `go-*` modules (258 modules; 7 did not load because their local
dependencies are out of step) found 4 reports, all `deep-equal-errors` and
all in `_test.go` files, each comparing on purpose so that the test fails
when the error changes. Three compare a whole expected value that holds
error fields, such as a slice of field errors or a parity report. They are
correct code, so in test files the rule reports only a call that passes an
error directly, such as `reflect.DeepEqual(err, test.wantErr)`. The fourth
is such a call and stays reported: a parity test compares the errors two
implementations return, `reflect.DeepEqual(oldErr, newErr)`, because both
are expected to build identical error values.

`reflect-value-compare` found nothing.

None is a defect, and none was filed.

## Tier, Generated Files, Versions, And Suppressions

Both need types. They skip generated files and packages with type
errors and honor ordinary suppressions; in test files `deep-equal-errors`
reports only calls that pass an error directly. Both support Go 1.25 and later.

## Fix

None, as upstream: the replacement depends on what the comparison meant.

## Compatibility

Two new rules. Both `correctness` rules join the `default` profile's
correctness preset, so this is a minor change that can add diagnostics; the
hit run above bounds them.
