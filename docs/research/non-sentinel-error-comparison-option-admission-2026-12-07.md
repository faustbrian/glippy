# Non-Sentinel Error Comparison Option Admission, 2026-12-07

## Defect

`sentinel-error-comparison` reports `err == ErrNotFound` and its switch
form, the comparison check of go-errorlint, but not a comparison between
two error values when neither is a package-level sentinel, such as
`err == lastErr`. go-errorlint reports those too: either side may be wrapped,
so the comparison misses the same error once any layer adds context. A
project that replaces golangci-lint's errorlint with Glippy loses that part
of the check. Part of DEVELOP-6744.

## Contract

`sentinel-error-comparison` gains the boolean option
`report-non-sentinel-comparisons`, off by default, so existing
configurations report exactly what they did. With it on, the rule also
reports `==` and `!=` between two error values when:

- neither operand is the untyped `nil`;
- neither operand names a package-level error variable, which keeps the
  existing sentinel path and its exclusions for unwrapped results; and
- one operand has the static type `error` and the other's type implements
  `error`.

The message is `comparing two error values by == misses wrapped errors`
under the message key `error-comparison`, with the help `use errors.Is
with the error you expect as its target`. No fix is offered, because which
operand is the target of `errors.Is` is a decision the rule cannot make. The
rule's existing scope applies: test files and the bodies of `Is` and `As`
methods are not checked, and switch statements stay limited to sentinel
cases.

## Near Misses

The fixture runs with the option off and on. Off, only the sentinel
comparison is reported. On, comparisons of two `error` values in both
operand orders, of an error with `*os.PathError`, and of a concrete error
type with an error are reported. Not reported either way: a comparison with
`nil`, between two package-level sentinels, and inside an `Is` method.

## Frequency And Classification

A read-only run with the option on, over the private application
monorepo's applications and the reusable `go-*` modules (256 modules; 7 did
not load because their local dependencies are out of step), using `glippy
lint --config=<file> --only=sentinel-error-comparison --reporter=short
./...` with:

```toml
version = 1

[lint]
profile = "default"

[lint.rules]
"sentinel-error-comparison" = "warn"

[lint.rule-options."sentinel-error-comparison"]
report-non-sentinel-comparisons = true
```

found 6 comparisons between two error values, beside the rule's existing
sentinel reports. Each compares errors by identity on purpose, which is
what go-errorlint also reports:

- two helpers that match an error only when it is the identical comparable
  value, each already marked `//nolint:errorlint` with that reason;
- a third identity helper that checks the dynamic type and comparability
  first;
- an error type's `Unwrap` that skips a duplicate category field;
- an authentication flow that compares a result with an exported error
  constant of a string-based error type, which the sentinel path does not
  treat as a sentinel because it is not a variable;
- an application's migration runner that treats a run error equal to the
  canceled context's error as a clean stop.

None is a defect. They are the cases the option exists to surface for a
project that wants go-errorlint's stricter rule, and why it stays off by
default.

## Preset

The rule stays in `restriction`. The option adds reports only when a
project turns it on.

## Tier, Generated Files, Versions, And Suppressions

Unchanged from the rule: types tier, test files and generated files are not
checked, packages with type errors are skipped, Go 1.25 and later, ordinary
suppressions.

## Fix

None for the new reports; the sentinel fix is unchanged.

## Compatibility

A new option that defaults to the previous behavior. This is a minor
change.
