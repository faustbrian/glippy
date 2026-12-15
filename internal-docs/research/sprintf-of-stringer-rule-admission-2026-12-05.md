# Sprintf Of Stringer Rule Admission, 2026-12-05

## Defect

Formatting a value that has a String method with the exact format `%s`
only calls that method:

```go
label := fmt.Sprintf("%s", status)
```

`status.String()` says the same thing directly and skips the format
parsing and reflection in fmt.

## Existing Coverage

This is the fmt.Stringer branch of Staticcheck's S1025. Glippy's
`unnecessary-sprintf` covers the other branches, a string, a type whose
underlying type is string, and a byte slice, and deliberately excludes
fmt.Stringer values, so before this rule no Glippy rule reported the shape.
gofmt's `-s` simplification and the gopls modernize analyzers adapted as the
`modernize` rule do not report it. `go vet`'s printf check only reports
mismatched verbs.

## Contract

The rule reports a call when:

- it calls the standard library `fmt.Sprintf`, through any import name or a
  dot import, with exactly two arguments and no `...`;
- the format is a compile-time constant equal to `%s`; and
- the argument's type implements `fmt.Stringer`, is not a type parameter or
  `reflect.Value`, and has no `Format` method with two parameters and no
  results in its method set.

These are Staticcheck's conditions, including its test for fmt.Formatter,
with two differences. Staticcheck does not check for `...`, so it reports
`fmt.Sprintf("%s", s...)` when `s` is a slice type with a String method and
offers a fix that changes the output; this rule skips spread arguments.
Staticcheck's String branch also reports in generated files, which this
rule skips like every Glippy style rule. On Staticcheck's own test data and
the extra fixtures in this change, the rule reports exactly the calls
Staticcheck reports with "should use String() instead of fmt.Sprintf".

## Near Misses

These do not report, and each has a fixture: a plain string, a type whose
underlying type is string or a byte slice (left to `unnecessary-sprintf`),
a `String` method with a parameter or without a result, a type that
implements fmt.Formatter, a value whose `String` method has a pointer
receiver, `reflect.Value`, a type parameter constrained by fmt.Stringer,
`%v`, two arguments, a spread argument list, a dynamic format, fmt.Sprint,
and a local function named Sprintf. A fixture runs this rule together with
`unnecessary-sprintf` and shows that each call is reported by one rule only.

## False-Positive Boundary

Every report is a call whose result is the String method's result whenever
fmt prints that method. When fmt might print something else, the call is
still reported, as Staticcheck does, but no fix is offered:

- the type also implements error, so fmt prints the Error method for `%s`;
- the static type is an interface, so the dynamic value may be nil or may
  implement error or fmt.Formatter;
- the static type is a pointer, so the value may be nil, which fmt prints
  as `<nil>` where a direct call would panic.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the
`style` preset with the style and performance categories, like the other
Staticcheck S1 ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve fmt.Sprintf and the method set. It visits
call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The fix `call-string-method` replaces the call with `x.String()`. An operand
that is not a primary expression is parenthesized, and so is one whose
leftmost operand is a composite literal, such as `pair{v}.status`, so the
result also parses in an if, for or switch header. The fix is withheld when
a comment inside the call but outside the argument would be lost. When the
fix leaves a qualified fmt import unused, the fix coordinator removes it. It
does not remove dot imports, so a call through `import . "fmt"` is reported
without a fix.

The fix is a suggestion, not a safe fix. fmt recovers a panic raised inside
String and prints a `%!s(PANIC=...)` marker, while a direct call lets the
panic propagate, so the two differ for a String method that panics.

## Frequency, Cost, And Dogfood

A read-only run of the rule over the 151 Go modules of the external
application codebase and the reusable `go-*` modules reported nothing.
Packages in go-identity, go-passkey and go-scim did not type-check against
the local sibling checkouts and were skipped. A text search found the `%s` form only
on errors and on redacting types that implement fmt.Formatter, which the
rule correctly leaves alone.

Each visited call does constant work plus one method-set lookup for
reported argument types. The focused benchmark is
`BenchmarkSprintfOfStringerPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so the new rule does
not change default output or any existing rule's findings. The curated
strict and pedantic profiles, which enable `style`, now include it. It is a
minor change.
