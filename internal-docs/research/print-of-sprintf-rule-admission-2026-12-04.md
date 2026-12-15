# Print Of Sprintf Rule Admission, 2026-12-04

## Defect

Passing the result of `fmt.Sprintf` to a print function that has a
formatting variant builds a string only to hand it on:

```go
t.Error(fmt.Sprintf("got %d, want %d", got, want))
```

`t.Errorf("got %d, want %d", got, want)` does the same in one call, and vet's
printf check then sees the format at the call that prints it.

## Existing Coverage

This is Staticcheck S1038. The compiler and `go vet` accept the call, gofmt's
`-s` simplification does not touch calls, and the modernize adapter has no
analyzer for it. Glippy's `unnecessary-format` and `unnecessary-sprintf`
report some inner `fmt.Sprintf` calls on their own, but neither reports the
print call around them.

## Contract

The rule reports a call, at its source range, whose only text argument is,
after parentheses, a call of the standard library `fmt.Sprintf`, when the
called function is one Staticcheck's S1038 covers:

- `fmt.Print`, `fmt.Sprint` and `fmt.Fprint`, and `fmt.Println`,
  `fmt.Sprintln` and `fmt.Fprintln` when the format is a string literal;
- `log.Print`, `log.Fatal`, `log.Panic` and their `ln` forms, as package
  functions or `*log.Logger` methods; and
- the `Error`, `Fatal`, `Log` and `Skip` methods of `*testing.T`,
  `*testing.B`, `*testing.F` and `testing.TB`, including through embedding.

A method is reported only when looking up its formatting variant on the same
receiver finds the variant of the same type, so a type that embeds
`*testing.T` and declares its own `Error` or `Errorf` is left alone.

## Same Output

The plain functions treat a single string differently from their formatting
variants in three ways, and the fix accounts for each:

- `Print`, `Sprint`, `Fprint`, `Fatal`, `Panic` and `log.Print` write the
  string unchanged, as the variant writes its formatted text. The fix only
  calls the variant.
- The `fmt` `ln` forms and `Panicln` always append a newline, to the output
  and, for `Panicln`, to the panic value. The fix appends `\n` to the format.
- `log.Println`, `log.Fatalln` and the testing methods append a newline,
  and their variants add one only when the text lacks it; the testing log
  removes one final newline before adding its own. The two forms differ only
  when the formatted text ends with a newline. The fix keeps the format when
  the text cannot end with one, and appends `\n` otherwise.

The text cannot end with a newline when the format ends in literal text
other than a newline, or its last directive formats a value of a predeclared
non-string type with a verb other than `%c`, quotes or hex-encodes a value of
a predeclared string type, or uses `%T`. Unused and missing arguments do not
matter there, because fmt reports them in text that ends with a closing
parenthesis.

Appending `\n` keeps the output only when the format parses the same way
with it and uses every argument, because fmt reports unused arguments after
the formatted text. The rule's format scanner mirrors fmt's parser for
formats without explicit argument indexes, and the append needs an
interpreted string literal. Like fmt, the scanner gives up on a width or
precision above one million, after which fmt ignores the rest of the format.
In every other case the rule reports without a fix.

Two side effects outside the printed text can still change. A logger whose
output is `io.Discard` skips formatting in the variant, so `String`, `Error`
or `Format` methods of the arguments no longer run. A testing method called
on `*testing.F` inside a fuzz target panics with a message that names the
method, which then names the variant. Both are recorded as known
limitations.

## Near Misses

These do not report, and each has a fixture: `fmt.Println` with a variable
format, a second argument after the `fmt.Sprintf` call, `fmt.Sprint` as the
inner call, `fmt.Printf` with a `fmt.Sprintf` format, a user type with
`Print` and `Printf` methods, a type that embeds `*log.Logger` and overrides
`Printf`, the Staticcheck embedding cases that override `Error` or `Errorf`,
a function-typed field named `Log`, `t.Logf`, a method expression, and
`os.Getenv`.

## False-Positive Boundary

Every report can be written as one call of the variant. Reports without a fix
are calls whose exact output the rule cannot prove, such as a dynamic format
passed to `log.Println`, a raw string format that needs a newline, or a
format with an explicit argument index.

## Parity With Staticcheck

Staticcheck's S1038 testdata, adapted as a fixture, reports the same 36
calls with Glippy at the same positions and leaves the same calls alone,
including `fmt.Println` with a variable format and the embedding cases
`e2.Error` and `e3.Error`. A run of both tools on the testdata gave the same
lines.

## Preset

The defect is noise and an extra allocation, not wrong behavior, so the rule
joins the `style` preset with the style and performance categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the functions and methods. It visits call
expressions, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fix `use-format-variant` renames the function to its variant,
deletes `fmt.Sprintf(` and the closing parenthesis, and appends `\n` to the
format where the output needs it. Arguments, comments inside them and their
layout are kept. The fix is withheld when a comment in the deleted text would
be lost, and a dot-imported function gets no fix.

A property fixture formats 35 awkward formats, each with an integer 10 and
the string "line\n", through `fmt.Println` and `t.Log`, and checks that every
offered fix produces the same text as the original call according to the
fmt package. A program and a test run over the original and fixed forms of a
larger fixture printed identical output, panic values and test logs.

When `unnecessary-format` or `unnecessary-sprintf` also reports the inner
call, both fixes edit it, and the fix coordinator applies neither. Both
findings are still reported, as a fixture checks together with
`printf-arguments`.

## Frequency, Cost, And Dogfood

A read-only run over the 261 modules under the external application codebase
and the reusable `go-*` modules, test files included, reported nothing and
hit no load errors. A text search found two candidate shapes; one calls
`Fatal` on a local interface, not `testing.TB`, which Staticcheck does not
report either, and the other is in a test behind the `integration` build
tag, which the run does not load.

Each visited call does constant work plus one pass over a constant format.
The focused benchmark is `BenchmarkPrintOfSprintfPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
