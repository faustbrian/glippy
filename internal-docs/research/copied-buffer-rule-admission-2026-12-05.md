# Copied Buffer Rule Admission, 2026-12-05

## Defect

A [`strings.Builder`](https://pkg.go.dev/strings#Builder) records its own
address on first use, and its `copyCheck` panics with "illegal use of
non-zero Builder copied by value" when a copy is written to. A
[`bytes.Buffer`](https://pkg.go.dev/bytes#Buffer) is not documented as
unsafe to copy and has no such check, but a copy shares the original's
backing array. When both copies are used afterwards, writes through one can
overwrite bytes the other still reports, and a `Reset` on one truncates
what the other sees later.

```go
func render(out strings.Builder) {
	out.WriteString("x") // panics if the caller already wrote to it
}
```

DEVELOP-6621 lists the case.

## Existing Coverage

`copied-lock` adapts go vet's copylocks analyzer, which covers `sync` types
and values with a `Lock` method or `noCopy` marker. Neither `strings.Builder`
nor `bytes.Buffer` has one, so nothing reports their copies. Staticcheck
does not either.

## Contract

The rule reports a value of a type that holds a `strings.Builder` or
`bytes.Buffer` by value, directly or through struct fields and array
elements, at these sites:

- the right-hand side of an assignment or declaration whose target isn't
  the blank identifier;
- a call argument, including variadic and interface arguments, except to
  builtins other than `append`, to `unsafe.Sizeof`, `Offsetof` and
  `Alignof`, and to conversions;
- a returned value, except a move: a local or parameter of the returning
  function itself, whose type holds a `bytes.Buffer` and no
  `strings.Builder`, whose address the function doesn't take, and which
  no function literal in it uses. Taking the address covers `&local`,
  `&local.field` and `&local[i]` through direct fields and array elements,
  slicing an array, a pointer-receiver method value such as
  `write := b.WriteString`, and a call to a pointer-receiver method, which
  may keep its receiver, as in `s.register()`. Each counts only when the
  addressed part holds a `bytes.Buffer`, the embedded field for a
  promoted method, so `json.Unmarshal(data, &m.meta)` and a promoted
  method of an embedded counter don't, and only when no pointer is followed on the way, so
  a method of a pointer field doesn't. Calling a `bytes.Buffer` method,
  as in `b.WriteString(x)`, doesn't keep the address and doesn't count;
- a sent value and a composite literal element;
- a range value variable;
- a variable a three-clause `for` statement declares, which Go 1.22 and
  later copy into each iteration, so a `strings.Builder` there panics on
  its second iteration;
- a value receiver or parameter declaration.

Only expressions that read an existing value count as copies: identifiers,
selectors, index expressions and dereferences other than `*call()`.

## Near Misses

Each has a fixture and does not report: pointers to a builder, slices and
maps of buffers (copying the header doesn't copy the elements), composite
literals and function call results, which are new values, a builtin `len`,
a range over indexes, method calls through a pointer, assignments to `_`,
a local `bytes.Buffer` returned as a move, `*call()` of a fresh pointer,
and `unsafe.Sizeof`.

## False-Positive Boundary

Like copylocks, the rule reports every copy of an existing value, including
a copy of a builder or buffer that was never written to, which is harmless.
Such code still reads as a hazard and is cheap to change to a pointer. A
value parameter is reported at its declaration and again at each call that
passes a variable, matching copylocks. Conversions are not treated as copy
sites. A `bytes.Buffer` copy is a defect only when both copies are
used afterwards; the rule does not follow later uses, so a copy whose
original is abandoned is still reported, except the local return the rule
treats as a move.

## Preset

A copied `strings.Builder` panics on its next write, and a copied
`bytes.Buffer` corrupts data when both copies are used. Adding a rule to
the default `correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the exact standard library types and to see
through struct fields. It visits each file once, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Switching a value to a pointer changes signatures and
call sites beyond the reported expression.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported nothing, and neither does Glippy
itself, although those modules use `strings.Builder` and `bytes.Buffer` in
727 files. The rule is preventive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
