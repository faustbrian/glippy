# Errors New Sprintf Rule Admission, 2026-12-04

## Defect

Formatting an error message with `fmt.Sprintf` and passing it to
`errors.New` takes two calls where one does:

```go
return errors.New(fmt.Sprintf("user %d not found", id))
```

`fmt.Errorf("user %d not found", id)` returns the same error. The two-call
form reads as if it meant something different, and it hides the format from
vet's printf check on `fmt.Errorf`.

## Existing Coverage

This is Staticcheck S1028. The compiler and `go vet` accept the call, gofmt's
`-s` simplification does not touch calls, and the modernize adapter has no
analyzer for it. Glippy's `unnecessary-format` and `unnecessary-sprintf`
report a `fmt.Sprintf` call with no directives or with a lone `%s`, wherever
it appears, but neither reports the `errors.New` wrapper.

## Contract

The rule reports a call, at its source range, when the standard library
`errors.New` is called with one argument that is, after parentheses, a call
of the standard library `fmt.Sprintf`.

## Same Error

Since Go 1.20, `fmt.Errorf` builds its message with the same formatter as
`fmt.Sprintf` and, when the format has no `%w` verb, returns
`errors.New(message)`. Without arguments and without a percent sign it
returns `errors.New(format)`. So for a format without `%w` the result has the
same type, the same message and no wrapped error. With `%w` the two differ:
`fmt.Errorf` wraps the operand and prints its message, while `fmt.Sprintf`
prints `%!w(...)`.

## Near Misses

These do not report, and each has a fixture: `fmt.Errorf`, `errors.New` with
a literal, a variable, `fmt.Sprint` or a concatenation, a method named `New`,
and a local function named `Sprintf`.

## False-Positive Boundary

Every report can be written as one `fmt.Errorf` call. The rule still reports
a format with `%w`, which is a bug in the original code, but offers no fix
for it.

## Parity With Staticcheck

Staticcheck's S1028 testdata reports the same single call with Glippy, at
the same position. The rule reports every call Staticcheck's pattern
matches.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `errors.New` and `fmt.Sprintf`. It visits
call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-fmt-errorf` deletes `errors.New(` and the closing
parenthesis and renames `Sprintf` to `Errorf` under the qualifier the file
already uses for fmt, so it needs no new import; when the `errors` import is
left unused, the fix coordinator removes it. The fix is offered only when the
format is a constant that fmt parses without a `%w` verb and without an
explicit argument index, and it is withheld when a comment outside the
`fmt.Sprintf` call would be lost. A dot-imported `Sprintf` gets no fix.
Fixtures check the fixed source type-checks, keeps comments inside the call,
removes the unused `errors` import and keeps a used one. A program run over
the fixed and original forms printed the same type, message and unwrapped
error for each case.

When `unnecessary-format` or `unnecessary-sprintf` also reports the inner
call, both fixes edit it, and the fix coordinator applies neither. Both
findings are still reported.

## Frequency, Cost, And Dogfood

A read-only run over the 261 modules under the external application codebase
and the reusable `go-*` modules, test files included, reported nothing and
hit no load errors. The rule is preventive.

Each visited call does constant work plus one pass over a constant format.
The focused benchmark is `BenchmarkErrorsNewSprintfPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
