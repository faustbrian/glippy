# Marshal Without Exported Fields Rule Admission, 2026-12-05

## Defect

encoding/json and encoding/xml see only exported struct fields. Encoding a
struct whose fields are all unexported writes an empty object, and decoding
into one throws the input away, with no error either way:

```go
type event struct {
	name string
}

json.Marshal(event{name: "start"}) // {}
```

Staticcheck reports this as SA9005. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

`unsupported-marshal` (SA1026) reports types the encoders reject, which
fail loudly. `invalid-unmarshal-target` reports non-pointer decode targets.
No Glippy rule reports a struct the codec accepts but cannot see into.

## Contract

The rule reports the argument of `json.Marshal`, `json.MarshalIndent`,
`json.Unmarshal`, `xml.Marshal`, `xml.MarshalIndent`, `xml.Unmarshal`, and
the `Encode` and `Decode` methods of the json and xml `Encoder` and
`Decoder` when the argument's static type, through at most one pointer, is
a struct that:

- has at least one field;
- has no exported field once embedded structs, and pointers to them, are
  replaced by their own fields, as Staticcheck's `FlattenFields` does; and
- has none of the codec's methods in its method set: `MarshalJSON` or
  `MarshalText` for json encoding, `UnmarshalJSON` or `UnmarshalText` for
  json decoding, and the `XML` and `Text` equivalents for xml.

As in Staticcheck, a pointer-receiver method does not count for a value
argument, an embedded non-struct type counts as a field named after the
type, and the first value of a single multi-value argument is checked.

## Near Misses

These do not report: empty structs, structs with any exported field directly
or through an embedded struct, types with the codec's own or Text methods,
including through embedding, and the other codec's methods counted only for
the other codec. Interface arguments other than an explicit conversion, and
type-parameter arguments, are not checked.
Staticcheck's SA9005 fixture and Glippy's near-miss fixture pin each.

## Parity With Staticcheck

On Staticcheck's SA9005 fixture the rule reports exactly the 19 lines
Staticcheck marks. It differs in one documented way: Staticcheck also follows
a local interface variable back to the struct assigned to it, such as
`var v any = event{}` followed by `json.Marshal(v)`; Glippy checks the static
type, unwrapping only an explicit conversion such as `json.Marshal(any(v))`.
Method-expression calls such as `(*json.Encoder).Encode(enc, v)` check
`v`; Staticcheck checks and reports the encoder. Messages name the type
relative to the current package and the methods that would make it
encodable, where Staticcheck prints the full type path.

## False-Positive Boundary

Every report names a struct the codec cannot read or fill. The call may
still be intentional: a test can assert that a type with private state
encodes as `{}` or ignores input, and xml still writes the element name. Such
calls need a reasoned suppression, as they do under Staticcheck.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. Adding a rule to the default preset is an adoption-affecting
change under the compatibility policy, so like the other correctness ports
in this queue it starts in `suspicious`, which the `strict` and `pedantic`
profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the call and its argument. It visits call
expressions, skips generated files and packages with type errors, as
Staticcheck skips generated code, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered: exporting fields, adding marshal methods, or removing the
call are design decisions.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported five calls, the same five Staticcheck v0.8.1 reports with
`-checks SA9005 -tests=true`, at the same positions. All five are in tests
that marshal or unmarshal a type with private state on purpose, to assert
that its JSON leaks no secret or private field: `go-identity/email`,
`go-identity/impersonation` and its `postgres` module,
`go-identity/oauth/onetap`, and `go-scim/postgres`. They are intentional
and need reasoned suppressions, as they would under Staticcheck; none is a
defect. The monorepo reported nothing.

Each matching call flattens the argument's struct once. The focused benchmark
is `BenchmarkMarshalWithoutExportedFieldsPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
