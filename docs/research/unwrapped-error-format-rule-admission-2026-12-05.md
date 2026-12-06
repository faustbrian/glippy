# Unwrapped Error Format Rule Admission, 2026-12-05

## Defect

`fmt.Errorf` formats an error with a verb other than `%w` and wraps
nothing:

```go
return fmt.Errorf("load config: %v", err)
```

The result keeps the cause's message but not the cause. `errors.Is` and
`errors.As` on it no longer find the original error, so every caller up the
stack loses the difference between, say, a not-found and a timeout. `%w`
prints the same text and keeps the error in the chain. The
[fmt.Errorf documentation](https://pkg.go.dev/fmt#Errorf) describes `%w`
and, since Go 1.20, several `%w` verbs in one call. This is DEVELOP-6606's
first candidate, part of DEVELOP-6600.

## Existing Coverage

No Glippy rule reported this; `errors-new-sprintf`, `nil-error-wrap`,
`log-and-return-error` and `errors-is-arguments` cover other shapes.
[go-errorlint](https://github.com/polyfloyd/go-errorlint) v1.8.0 reports it
as its `errorf` check, and golangci-lint enables it with errorlint in the
document, ship, checkout and rate apps.

## Contract

The rule reports each argument of a call to the standard `fmt.Errorf` whose
type implements `error` and that a directive other than `%T` formats, when
the format is constant, parses, and has no `%w` directive at all. Explicit
argument indexes and star widths and precisions are followed. A call that
wraps something else, such as `fmt.Errorf("%w: %v", ErrInvalid, err)`, is
left to the opt-in `unwrapped-error-cause` rule.

The unsafe `use-wrap-verb` fix replaces a plain `%v` or `%s` with `%w`.

The ticket asked for a suggestion fix offered only when a call has exactly
one error operand. The rule instead offers an unsafe fix on every plain
`%v` or `%s` error operand, including several in one call: Go 1.20 and
later accept several `%w` verbs, and the fix is unsafe rather than a
suggestion because applying it changes what `errors.Is` and `errors.As`
find. With two or more `%w` verbs the result's `Unwrap` method returns
`[]error`, so `errors.Unwrap` on it returns nil afterwards; the fix's
limitation says so.

## Near Misses

These do not report, and each has a fixture: `err.Error()`, a string, which
is how code drops a cause on purpose; `%T`; `nil`; non-error arguments;
non-constant formats; formats that do not parse, such as `%!`; calls with
`args...`; and wrappers of `fmt.Errorf` other than the function itself. The
fix is withheld for `%q`, flags such as `%+v`, widths such as `%10v`,
explicit indexes, a format that is a named constant, a literal with an
escape sequence before the verb, and a raw string that held a carriage
return. Fixtures also cover a fix after a star width in another directive
(`%*d: %v`), after `%%`, after an escape that follows the verb, on two
error operands in one call, and on an operand of a generic type
constrained by `error`.

## False-Positive Boundary

Dropping a cause on purpose is legitimate, for example at an API boundary
that must not leak a dependency's errors. The rule cannot see that intent,
which `err.Error()` or a suppression with a reason expresses. The common
deliberate form, wrapping an owned sentinel and printing the cause as text,
is outside this rule by construction.

## Frequency And Classification

A read-only run over the 266 modules under the application monorepo's
`apps` and `~/Developer/golib` found 35 reports in production code and 7 in
tests:

- 29 are in the track app's carrier normalizers (a2b, bring, dpd and posti),
  where small decode helpers format a validation error with `%v` and the
  caller then wraps the package's `ErrInvalidResponse` around that text.
  The detail is only ever shown, never matched, so the loss is harmless
  today, but `%w` would cost nothing;
- 5 are go-search's conformance harness and 1 is glippy's configuration
  error text, which print the cause for a person to read;
- 7 are test helpers in go-search, go-filesystem and go-http-signature.

None was confirmed as a defect. In the track normalizers the outer frame
formats the result with `%v` again, so `%w` in the inner call would change
nothing that a caller can observe.

## Preset

The rule joins the opt-in `restriction` preset. Its 35 production reports
held no defect, and reporting code that loses nothing observable does not
meet the bar of the `suspicious` preset. A code base that wants every error
chain kept can enable it. It covers errorlint's `errorf` check for calls
that wrap nothing; errorlint's default, `errorf-multi=true`, also reports
causes printed beside a wrapped value, which `unwrapped-error-cause`
covers, also in `restriction`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for constant formats and argument types. It visits
calls, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions. It does not read
`//nolint:errorlint`.

## Fix

`use-wrap-verb` is unsafe, because `errors.Is` and `errors.As` on the
result start to find the cause, which is the intended change but a change
in behavior. The printed text stays the same: `%w` formats its operand like
`%v`. A fixture checks the fixed calls.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.
