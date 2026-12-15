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
reports what go-errorlint v1.8.0's comparison check reports and the
sentinel path does not:

- `==` and `!=` where either operand has the static type `error` and
  neither is the untyped `nil`, whatever the other operand's type. That
  includes `err == lastErr`, `err == value` with `value` of type `any`,
  `r == ErrAbort` with `r` from `recover()`, a comparison of a concrete
  error type with a sentinel, a comparison between two package-level
  variables, and a comparison with a local variable that holds only
  package-level errors, such as the value of `range []error{ErrA, ErrB}`.
  The sentinel path keeps its exclusion for such range values; only the
  option reports them.
- every case of a switch on an `error` tag that is not `nil` and is not
  already reported as a sentinel case, including sentinel cases of a
  switch whose tag holds only package-level errors.

The comparison message is `comparing an error by == misses wrapped errors`
under the message key `error-comparison`, and the switch message is
`switch case last compares the error by == and misses wrapped errors`
under `error-switch-case`. No fix is offered, because which operand is the
target of `errors.Is` is a decision the rule cannot make.

Both paths leave alone a sentinel compared with an error documented to be
returned unwrapped, such as `err == io.EOF` after `Read`, also when the
error is held in a variable of type `any`.

## Remaining Differences From go-errorlint

- Test files are not checked, as for the rest of the rule.
- Comparisons inside `As(any) bool` methods, and inside function literals
  in `Is` and `As` methods, are not reported; go-errorlint exempts only the
  `Is(error) bool` method body itself.
- Every offending switch case is reported; go-errorlint reports the first
  per switch.
- A comparison or case whose operand is a call to `fmt.Errorf`,
  `errors.New` or `errors.Join`, or a local variable declared from one, is
  left to `fresh-error-comparison`, which reports it as always false, so
  the two rules do not report the same comparison twice.
- The list of sentinels returned unwrapped is the rule's extended one, and
  a variable counts only through its reaching assignment, as the rule's
  limitations describe.
- Comparisons outside function bodies, such as in package-level variable
  initializers, are not checked.
- The exclusion for fresh error values relies on `fresh-error-comparison`
  being enabled. With that rule off, or with `--only` selecting this rule
  alone, a comparison such as `err == fmt.Errorf(...)` is reported by
  neither rule.

Like go-errorlint, the rule does not report operands whose type is a type
parameter constrained by `error`, because their static type is not
`error`.

## Near Misses

The fixture runs with the option off and on, with `fresh-error-comparison`
enabled beside it. Off, only the sentinel comparisons and the sentinel
switch case are reported. On, each case listed in the contract is
reported, including a function-local `errStop` returned from a callback, a
struct field, `recover()`'s value, the range value, and switch cases with a
local error and with a sentinel on a tag that holds only sentinels. Not
reported either way: comparisons with `nil`, a generic
`func eq[E interface{ error; comparable }](a, b E)`, `err == io.EOF` and an `any`
value compared with `io.EOF` after `Read`, the body of an `Is` method, a
switch on a non-error tag, and `err == fmt.Errorf("wrap: %w", ErrA)` and
`case fmt.Errorf("x")`, which only `fresh-error-comparison` reports.

## Frequency And Classification

A read-only run with the option on, over the external application
codebase's applications and the reusable `go-*` modules (256 modules; 7 did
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

found 17 reports beyond the rule's existing sentinel reports. Each compares
errors by identity on purpose, which is what go-errorlint also reports:

- two helpers that match an error only when it is the identical comparable
  value, each already marked `//nolint:errorlint` with that reason;
- a third identity helper that checks the dynamic type and comparability
  first;
- an error type's `Unwrap` that skips a duplicate category field;
- an authentication flow that compares a result with an exported error
  constant of a string-based error type, which the sentinel path does not
  treat as a sentinel because it is not a variable;
- an application's migration runner that treats a run error equal to the
  canceled context's error as a clean stop;
- two HTTP middlewares that compare a `recover()` value with
  `http.ErrAbortHandler` to re-panic it, as `net/http` itself does, where
  `errors.Is` does not apply to a panic value of type `any`;
- 9 switch cases in one module: 4 map the value of a range over known
  sentinels, already matched with `errors.Is`, to their own sentinels, and
  5 translate an error category that the same function returns directly or
  through a helper that returns the sentinels unwrapped.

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
