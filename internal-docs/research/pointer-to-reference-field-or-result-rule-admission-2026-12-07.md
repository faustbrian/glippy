# Pointer To Reference Field Or Result Rule Admission, 2026-12-07

## Candidate

Row B21 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md).
`pointer-to-reference-type` reports parameters that point to an interface,
map, channel, or function; its admission narrowed it to parameters because
a decode target or an error out-parameter needs the pointer. Fields and
results were left untracked. This record admits them as a separate
restriction rule, `pointer-to-reference-field-or-result`.

```go
type Cache struct {
	entries *map[string]int
}

func load() (*io.Reader, error)
```

The [Uber style guide](https://github.com/uber-go/guide/blob/master/style.md#pointers-to-interfaces)
says a pointer to an interface is almost never needed, and
[Code Review Comments](https://go.dev/wiki/CodeReviewComments#pass-values)
holds these types by value.

## Existing Coverage

`pointer-to-reference-type` covers parameters only. The compiler, `go vet`
and Staticcheck do not report fields or results.

## Contract

The rule visits every struct type and every function signature, including
interface methods, function types and function literals. It reports a
field or result whose type is a pointer to a type whose underlying type is
an interface, map, channel, or function. Embedded fields are named after
their type. Pointers to type parameters are not reported.

Positives with fixtures: map, interface, channel, named function, named
map, an imported named map (`http.Header`), and generic named maps as
fields, embedded or not, several names in one field, and interface,
map and function results of declarations, an interface method and a
function literal. Near misses: a map field by value, pointers to `int`,
slices and structs, a generic `*T` result, and a pointer parameter, which
belongs to `pointer-to-reference-type`.

## Frequency And Classification

A capped, read-only run over the golib `go-*` modules and applications A–D
of the external application codebase reports 20 findings, 17 in golib and
3 in the applications, none in tests. All are pointers to named map types
in JSON document structs, where `omitempty` on the pointer separates an
absent member from an empty object. They are correct by the contract and
a deliberate encoding choice, which is the legitimate use the preset
allows for. One golib module did not load because of a type error in its
tests.

## Presets

A field that encodes presence, as above, or that several holders share so that replacing the map or interface
through one is seen by all of them is a legitimate use, so the rule is a
restriction rule, not pedantic like its parameter sibling.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the pointed-to type. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: removing the pointer changes every use of the field or result.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
