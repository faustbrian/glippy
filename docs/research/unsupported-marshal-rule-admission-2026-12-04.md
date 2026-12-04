# Unsupported Marshal Rule Admission, 2026-12-04

## Defect

encoding/json and encoding/xml cannot encode channels or functions, and
encoding/json cannot encode maps whose keys are neither basic types nor text
marshalers. A value that is or reaches such a type through
encoded fields fails every time:

```go
type Job struct {
	Done chan struct{} // json: unsupported type: chan struct {}
}

json.Marshal(job)
```

Staticcheck reports this as SA1026. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

`invalid-unmarshal-target` covers non-pointer unmarshal targets, the
opposite direction. No Glippy rule models what the encoders accept.

## Contract

The rule reports the argument of `json.Marshal`, `json.MarshalIndent`,
`xml.Marshal`, `xml.MarshalIndent`, or the `Encode` method of `json.Encoder`
or `xml.Encoder` when the argument's static type, or the first result of a multi-value call,
cannot be encoded, with the
path to the offending field, such as `via x.T7.T3.Ch`. It follows each
encoder's rules on static types as Staticcheck's models do: exported fields
and embedded structs with encoding/json's dominance rules and `json` tags;
encoding/xml's `xml` tags, attributes, character data, comments, inner XML,
and name conflicts; `MarshalJSON`, `MarshalXML`, `MarshalXMLAttr`, and
`MarshalText` methods, with pointer-receiver methods applying only to
addressable values; byte slices; and cyclic pointer types for xml.

## Near Misses

These do not report, and Staticcheck's own fixtures or Glippy's extra
fixture cover each: fields excluded with `-` tags, unexported fields, types
with marshal methods, pointer-receiver marshalers reached through an
addressable value, interface values, type-parameter map keys, recursive
struct types, embedded fields that cancel each other out, xml character
data, comments and string inner XML, and structs that encoding/xml rejects
for a tag error first, including a comment field that is not a byte slice
or array.

## Parity With Staticcheck

On Staticcheck's SA1026 fixtures and on Glippy's extra fixture of 57 calls,
which exercises every encoder rule above, including multi-value arguments,
marshal methods spelled through `[]uint8` and aliases, `,any,attr` fields,
namespaced XMLName conflicts, and embedded structs reached with different
addressability, the rule's diagnostics are identical to Staticcheck v0.8.1's
output, position and message, and the test pins that output verbatim.

The rule differs in three documented ways. It does not follow an explicit
conversion to an interface, such as `json.Marshal(any(ch))`, or a local
variable back to its concrete value; Staticcheck does. It does not report
complex numbers, like Staticcheck, although encoding/json rejects them. And
where Staticcheck does not terminate, it reports an inner-XML field of a
self-referential pointer type as a cyclic type, and stops without a report
on a comment field of such a type or a struct that embeds itself through a
pointer; a separate fixture pins both.

## False-Positive Boundary

Every report names a type that the encoder model rejects when it reaches it,
as Staticcheck's model does.
Reaching it depends on the static type: a field of interface type may hold
an encodable value and is not followed, and a value that is always nil at
run time is still reported, as in Staticcheck.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The call fails on every run, but adding a rule to the default
preset is an adoption-affecting change under the compatibility policy. Like
the other correctness-category rules admitted this cycle, it starts in
`suspicious`, which the `strict` and `pedantic` profiles enable.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the call and walk the argument's type. It
visits call expressions, skips generated files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered: whether to exclude the field, change its type, or add a
marshal method is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Ten `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, the three `go-scim` modules, and the four `go-oauth-server`
modules), so they were not checked.

Each matching call walks the argument's type once, remembering visited
types. The focused benchmark is `BenchmarkUnsupportedMarshalPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
