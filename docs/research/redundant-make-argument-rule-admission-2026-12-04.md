# Redundant Make Argument Rule Admission, 2026-12-04

## Defect

The `make` builtin has defaults for its size arguments. A channel is
unbuffered unless a buffer size is given, and a slice's capacity is its
length unless a capacity is given:

```go
done := make(chan struct{}, 0)
buffer := make([]byte, size, size)
```

Both calls spell out the default, and the extra argument suggests a buffer
or spare capacity that is not there.

## Existing Coverage

This is Staticcheck S1019. The compiler and `go vet` accept both calls,
gofmt's `-s` simplification does not rewrite them, and the `modernize`
adapter has no analyzer for them. No Glippy rule reports them.

## Contract

The rule reports the last argument of a call to the predeclared `make`, at
its source range, when either:

- the call has two arguments, the type's core type is a channel, and the
  size is an integer literal, optionally signed or parenthesized, whose value
  is zero; or
- the call has three arguments and the length and capacity are written the
  same way, ignoring parentheses, refer to the same objects, and are free of
  side effects.

An expression is free of side effects when it is built from identifiers,
literals, field and package selectors, indexing, slicing, type assertions,
dereferences, unary and binary operators other than channel receives,
conversions, and calls of the `len`, `cap`, `min` and `max` builtins.
Indexing, slicing, type assertions and dereferences can panic, but the first
evaluation panics in exactly the same case.

A type parameter's core type is a channel when its constraint has type
terms, including those of embedded interfaces, and every term has a channel
underlying type.

## Near Misses

These do not report, and each has a fixture: a zero length for a slice,
including a type parameter whose core type is a slice, a named constant of
zero, a nonzero buffer, zero written as `0*1`, `^-1` or `0.0`, a zero size
hint for a map, a constraint with a slice term in an embedded interface,
different length and capacity in every expression form the rule compares,
the same value spelled differently such as `1` and `0x1`, function and
method calls, channel receives, the `copy` builtin, type assertions to
different types, composite literals, a local variable named `make`, and
other builtins and calls.

## False-Positive Boundary

A report is an argument whose removal leaves the program unchanged. The
named-constant and map cases follow Staticcheck: a constant of zero may be
platform-specific or left from debugging, and Staticcheck does not report a
zero map hint. Staticcheck also reports a repeated call such as
`make([]T, f(), f())` and a repeated receive such as
`make([]T, <-ch, <-ch)`; their two evaluations may return different values
or have effects, so Glippy reports only side-effect-free sizes. Sizes built
from other forms, such as function literals, are not compared.

## Staticcheck Parity

Every positive in Staticcheck v0.8.1's S1019 fixtures under `go1.0` and
`go1.18` reports in Glippy on the same line, and none of their negatives
does. Staticcheck reports the length of a slice call and Glippy reports the
repeated capacity, the argument its fix removes. The fixed sources build.

## Preset

The argument is noise rather than wrong behavior, so the rule joins the
`style` preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the builtin, the channel core type, and the
objects of the size expressions. It visits call expressions, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

The safe fix `remove-make-argument` deletes the last argument together with
the comma before it, so `make(chan int, 0)` becomes `make(chan int)` and
`make([]int, n, n)` becomes `make([]int, n)`. A trailing comma after the
removed argument stays, which is still valid Go. The fix is withheld when a
comment in the removed text would be lost.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application monorepo
at `ae64a43e27` and the 93 local `go-*` and Glippy modules reported nothing.
The rule is preventive. Staticcheck v0.8.1 could not run on these modules
because they require Go 1.27.

Each call costs constant work unless both sizes are compared. The focused
benchmark is `BenchmarkRedundantMakeArgumentPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
