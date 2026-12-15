# Escaped Regexp Literal Rule Admission, 2026-12-04

## Defect

A regular expression written as an interpreted string literal has to escape
each backslash twice, once for Go and once for the regexp syntax:

```go
version := regexp.MustCompile("\\d+\\.\\d+")
```

The pattern the regexp package reads is `\d+\.\d+`, but readers have to undo
the Go escapes in their head, and a missing backslash silently changes the
pattern. A raw string literal holds the pattern exactly as the regexp package
reads it.

## Existing Coverage

This is Staticcheck S1007. The compiler and `go vet` accept the literal,
gofmt's `-s` simplification does not rewrite string literals, and the
modernize adapter has no analyzer for it. No Glippy rule covers it;
`invalid-regexp` and the other regexp rules check what a pattern means, not
how it is spelled.

## Contract

The rule reports a string literal, at its source range, when:

- it is the first argument of `regexp.Compile`, `regexp.MustCompile`,
  `regexp.CompilePOSIX`, `regexp.MustCompilePOSIX`, `regexp.Match`,
  `regexp.MatchReader` or `regexp.MatchString`, resolved through types, and
  parentheses around it are allowed;
- it is an interpreted string literal that contains `\\`; and
- every escape in it is `\\`, and its value contains no backquote and no
  carriage return.

Under those conditions the raw string literal made of the value between
backquotes has exactly the same value.

## Near Misses

These do not report, and each has a fixture: raw string literals, literals
that also use `\n`, `\t`, `\r`, `\"`, `\x41` or `é`, a value with a
backquote, literals without any backslash, constants, variables, function
results, concatenations, `regexp.QuoteMeta`, the subject argument of
`regexp.MatchString` and of the `(*regexp.Regexp).MatchString` method, and a local type or function named `MustCompile`.

## False-Positive Boundary

A report is a literal that has an equivalent raw form. Literals that need any
other escape are left alone because their raw form would either change the
value or need a literal control character in the source.

## Parity With Staticcheck

Staticcheck's S1007 testdata reports the same two literals with Glippy, at
the same positions, and leaves the same seven calls alone. Staticcheck only
checks `regexp.Compile` and `regexp.MustCompile`; this rule also checks the
POSIX variants and the three `Match` functions, whose first argument is a
pattern too. That only adds reports and is recorded in the rule's known
limitations.

## Preset

The defect is readability, not behavior, so the rule joins the `style`
preset with the style category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the regexp functions. It visits call
expressions, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-raw-string` replaces the literal with the raw literal of
the same value. The literal is a single token, so no comment can be lost.
A fixture compiles the fixed patterns and checks that they round-trip.

## Frequency, Cost, And Dogfood

A read-only run over the 261 modules under the external application codebase
and the reusable `go-*` modules, test files included, reported nothing and
hit no load errors. The rule is preventive: patterns in those trees are
already written as raw strings.

Each visited call does constant work plus one pass over the literal. The
focused benchmark is `BenchmarkEscapedRegexpLiteralPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
