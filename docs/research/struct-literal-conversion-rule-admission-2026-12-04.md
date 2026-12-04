# Struct Literal Conversion Rule Admission, 2026-12-04

## Defect

A composite literal can copy every field of one struct value into another
struct type whose fields are the same:

```go
response := Response{ID: record.ID, Name: record.Name}
```

Go converts between struct types whose underlying types are identical,
ignoring tags, so `Response(record)` says the same thing. The literal lists
each field by hand, and a field later added to both types must also be added
to every such literal, or it is silently left at its zero value.

## Existing Coverage

This is Staticcheck S1016. The compiler and `go vet` accept the literal,
gofmt's `-s` simplification does not rewrite it, and the `modernize` adapter
has no analyzer for it. No Glippy rule reports it.

## Contract

The rule reports a composite literal, at its source range, when:

- its type is written out and is a defined struct type, directly or through
  an alias;
- it sets every field of that type, either in order or by key, and each
  value is the selector `v.f` of the same-named field `f` of one variable `v`;
- the variable's type is a different defined struct type, directly or
  through an alias, declared in the same package as the literal's type; and
- the two struct types are identical when tags are ignored, so they have the
  same field names, types, embedding, and order.

Under these conditions the Go specification allows the conversion `T(v)`.

## Near Misses

These do not report, and each has a fixture: a copy into the same type,
including one where a side names the type through an alias,
fields from two different variables, swapped or partial fields, an empty
literal, a literal value or call result among the fields, fields copied
through a pointer or a named pointer type, nested selectors such as
`w.inner.a`, fields of an unnamed struct variable, an unnamed target struct
type, a defined non-struct target type, target fields in a different order,
fields of a generic instance whose field types differ (`T4[any]` from
`T3[int]`), package-qualified variables such as `os.Stdin`, a literal with
an elided type inside another composite literal, and literals whose address
is taken, with or without parentheses. A fixture with two packages shows
that types from two different packages are not reported, while two types of
one other package are.

## False-Positive Boundary

A report is a literal that the conversion reproduces exactly. Types from
different packages are left alone, as Staticcheck does, because they may
match only by coincidence and stop matching when one of them gains a field.
The copied value must be a plain variable, so evaluating it once instead of
once per field changes nothing. Literals whose address is taken are left
alone because a conversion cannot be addressed.

## Staticcheck Parity

Every Staticcheck v0.8.1 S1016 fixture under `go1.0`, `go1.8`, `go1.9` and
`go1.18` reports the same twelve positives at the same positions in Glippy,
and the fixed sources build. Staticcheck's go1.7 fixture expects tags to
block the conversion, which no longer applies to Go 1.25 and later. Two
deliberate differences: Staticcheck reports `&(T{v.a, v.b})`, whose suggested
conversion cannot be addressed, and a copy into the same type when one side
names it through an alias, whose conversion does nothing; Glippy reports
neither.

## Preset

The literal is longer than needed rather than wrong, so the rule joins the
`style` preset with the style and complexity categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to compare struct types. It visits each file once,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

The safe fix `convert-struct-value` replaces the literal with the literal's
type text followed by the variable in parentheses, such as `T4[int](pair)`.
The fix is withheld when a comment inside the literal would be lost.

## Frequency, Cost, And Dogfood

A read-only run over the 12 Go modules of the private application monorepo
at `ae64a43e27` and the 93 local `go-*` and Glippy modules reported 25
literals: 18 in the ship and postal applications, of which 6 are in tests,
and 7 in Glippy, `go-identity` and `go-oauth-server`. Every sampled hit is a
whole-value copy between two types with identical fields, such as wire types
built for JSON encoding, and the fix applies to each. Two modules did not
load for reasons unrelated to the rule. Staticcheck v0.8.1 could not run on
these modules because they require Go 1.27, so the comparison with
Staticcheck rests on its own fixtures.

Each composite literal costs a walk over its elements. The focused
benchmark is `BenchmarkStructLiteralConversionPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
