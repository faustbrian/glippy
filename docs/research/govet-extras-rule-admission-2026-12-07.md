# Govet Extras Rule Admission, 2026-12-07

## Decision

Admit three golang.org/x/tools analyzers that golangci-lint's `govet` runs
with `enable-all` but plain `go vet` does not, as adapted rules:

- `deep-equal-errors` (`correctness`) adapts `deepequalerrors`;
- `reflect-value-compare` (`correctness`) adapts `reflectvaluecompare`;
- `invalid-mux-pattern` (`suspicious`) adapts `httpmux`.

A project that replaces golangci-lint's `govet` with Glippy otherwise loses
these checks. Part of DEVELOP-6744.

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
- `invalid-mux-pattern` reports a constant pattern passed to `http.Handle`,
  `http.HandleFunc` or the `*http.ServeMux` methods that uses Go 1.22 syntax,
  such as a method, a host or a wildcard, in a module whose go directive is
  older than 1.22. There the mux matches the pattern literally and the route
  never serves its requests. The rule's minimum Go version is 1.18 and its
  maximum is 1.22 (exclusive), so it reports nothing for newer modules,
  which is where upstream is silent too.

The rule for errors and `reflect.Value` is `correctness`, because a
comparison of either is wrong whatever the values. The mux rule is
`suspicious`, because a literal path containing braces is legal before
Go 1.22.

## Fixtures

Each rule's fixture reproduces the upstream golang.org/x/tools testdata for
its analyzer, positives and near misses alike:

- `deep-equal-errors`: nine reported comparisons, including an error inside a
  struct, an array, a map key or value and `*os.PathError`; near misses
  compare two integers, an integer with an error, and a type that implements
  error without holding one. The same comparison in a `_test.go` file is not
  reported.
- `reflect-value-compare`: `==`, `!=` and `DeepEqual` against another Value
  or an interface are reported; comparisons with `reflect.Value{}` and
  between two interfaces are not.
- `invalid-mux-pattern`: four enhanced patterns on `http` and a mux are
  reported in a Go 1.21 module; an old-style pattern, patterns invalid in
  Go 1.22 syntax, a different `net/http` function and same-named functions
  and methods of other types are not. The same file in a Go 1.25 module
  reports nothing.

## Frequency And Classification

A read-only run of `glippy check -W
deep-equal-errors,reflect-value-compare,invalid-mux-pattern --reporter=short
./...` over the private application monorepo's applications and the
reusable `go-*` modules (258 modules; 7 did not load because their local
dependencies are out of step) found 4 reports, all `deep-equal-errors` and
all in `_test.go` files. Each compares a whole expected value that holds
error fields, such as a slice of field errors or a parity report, with
`reflect.DeepEqual` on purpose: the test should fail when the error changes.
They are correct code, so the rule skips test files, as
`sentinel-error-comparison` does, and reports nothing on the corpus.

`reflect-value-compare` found nothing. `invalid-mux-pattern` found nothing by
construction: every module's go directive is 1.22 or later, where the rule
does not run, and its fixture covers a Go 1.21 module.

None is a defect, and none was filed.

## Tier, Generated Files, Versions, And Suppressions

All three need types. They skip generated files and packages with type
errors and honor ordinary suppressions; `deep-equal-errors` also skips test
files. `deep-equal-errors` and
`reflect-value-compare` support Go 1.25 and later; `invalid-mux-pattern`
supports modules from Go 1.18 up to, but not including, Go 1.22.

## Fix

None, as upstream: the replacement depends on what the comparison meant.

## Compatibility

Three new rules. The two `correctness` rules join the `default` profile's
correctness preset, so this is a minor change that can add diagnostics; the
hit run above bounds them.
