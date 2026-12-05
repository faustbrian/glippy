# Map Key Conversion Not Inlined Rule Admission, 2026-12-05

## Defect

Converting a byte slice to a string copies the bytes and usually
allocates. Map keys cannot be byte slices, so code that looks up a map by
bytes converts them. The compiler skips the copy when the conversion is
written directly as the key of a map read, `m[string(b)]`, because the
temporary string cannot outlive the lookup. Storing the conversion first
loses that:

```go
key := string(name)  // copies name
count := counts[key]

count := counts[string(name)] // no copy
```

This holds even when the key is used several times: two inline lookups
cost nothing extra, while one stored conversion costs a copy.

Staticcheck reports this as SA6001. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Why It Was Deferred

The [performance preset admission](performance-preset-admission-2026-08-14.md)
deferred SA6001 because the optimization depends on where the conversion is
written and what the result is used for. The compiler's allocation-free
form applies only to a conversion placed in the index of a map read. A map
write stores the key and must copy it, and any other use of the string, such
as a comparison, a call argument, a capture by a closure, or a value merged
with another at a branch, needs the string itself. Reporting a stored
conversion with any of those uses would suggest a rewrite that saves
nothing.

The rule follows Staticcheck's conditions on SSA, which settles that
contract: a conversion is reported only when it has at least one use and
every use is a map read whose index expression is a plain identifier. Map
writes, `delete`, increments (a read and a write), comparisons, calls,
closure captures, branch merges, string indexing, conversions to interface
keys, and parenthesized index expressions all disqualify it, and each has a
negative fixture.

## Existing Coverage

No Glippy rule reports this. `inefficient-io-string-write` and
`string-range-rune-conversion` report other conversions that the compiler
or a better API can avoid; they never fire on the same conversion.

## Contract

The rule reports a conversion to the predeclared `string` type from a slice
whose element type is a byte, or from a type parameter whose type set holds
such a slice, when every use of the result, ignoring SSA debug references,
is a map read (plain or comma-ok) with the result as the key and the index
written as a plain identifier. The finding covers the conversion
expression. The message is Staticcheck's: "m[string(key)] would be more
efficient than k := string(key); m[k]".

For a type parameter, the rule computes the byte slice terms of the
constraint's type set: a union contributes its byte slice terms, the type
elements of an interface intersect (a `~` term matches any type with that
underlying type, a plain term only an identical type), methods do not
restrict the terms, and a constraint whose type set is comparable holds no
slice. The conversion counts when at least one byte slice term remains.

## Near Misses

These do not report, and each has a fixture: a conversion already inline in
the index, a stored conversion also used elsewhere, map writes, `delete`,
`m[k]++`, a parenthesized index, an unused or blank-assigned result, a
closure capture, a value merged at a branch, an interface-keyed map, string
indexing, a rune slice, a conversion from an integer, a named string target
type, a comparison, a `[]byte` conversion from a string, and type
parameters whose type set holds no byte slice (`~string`, `string`, a
comparable constraint, an intersection that removes `[]byte`, an
intersection of two different named byte slice types without `~`, and rune
slice constraints). Positive fixtures cover intersections of `~` and plain
terms in each combination.

## Parity With Staticcheck

On Staticcheck's SA6001 fixtures the rule reports exactly Staticcheck's two
positives, the stored conversion used only by lookups and the generic
conversion, and not the one also passed to `println`. On the wider parity
fixture the differences are deliberate:

- Staticcheck reports a type parameter constrained by both `comparable`
  and `~string | []byte`. That type set is only `~string`, which holds no
  byte slice, so the rule does not.
- Staticcheck misses `[]uint8` written without the `byte` alias. It is the
  same type and the compiler applies the same optimization, so the rule
  reports it.

## Preset

The rule joins the `performance` preset with the performance category. The
finding is a missed optimization, not a defect, so it belongs with the
other opt-in performance rules that the `strict` and `pedantic` profiles
enable.

## Tier, Generated Files, Versions, And Suppressions

The rule runs on SSA with debug mappings, which it uses to locate the
conversion expression for generic conversions that carry no position. It
checks each function and function literal; package-level variable
initializers are not checked. It skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Moving the conversion into each lookup reads the byte
slice at every lookup, so it changes behavior if the slice changes between
the conversion and a lookup. The rule does not prove that, as Staticcheck
does not.

## Frequency, Cost, And Dogfood

A read-only run over every Go module in the private application monorepo at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy
itself reported nothing. Eight `go-*` modules did not load because their
local dependencies are out of step (`go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`), so
they were not fully checked. Selecting the rule turns on SSA debug
mappings. The `strict` and `pedantic` profiles already select rules that
require them, but the `performance` preset on its own previously needed no
SSA at all and now builds it with debug mappings; that cost applies only to
configurations that select this rule, and
`BenchmarkPerformanceRulesPackageAnalysis` now measures it with the other
performance rules.

## Compatibility

This is a new rule in the `performance` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a
minor change. The `strict` and `pedantic` profiles now include it.
