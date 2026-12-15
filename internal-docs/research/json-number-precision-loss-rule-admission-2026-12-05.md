# JSON Number Precision Loss Rule Admission, 2026-12-05

## Defect

`encoding/json` stores a JSON number decoded into an interface value, such as
`any`, `map[string]any` or `[]any`, as a `float64` unless the decoder calls
`UseNumber`. A `float64` holds integers exactly only up to 2^53, so larger
identifiers, amounts in minor units and nanosecond timestamps from carriers
and payment providers come back rounded, without an error:

```go
var payload map[string]any
_ = json.Unmarshal(body, &payload)
id := int64(payload["id"].(float64)) // 9007199254740993 becomes ...992
```

This is part of DEVELOP-6615 under DEVELOP-6600.

## Sources

The `encoding/json` documentation for `Unmarshal` ("float64, for JSON
numbers" when storing into an interface value) and for `Decoder.UseNumber`.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports decoding into
interface values without `UseNumber`.

## Contract

The rule reports `json.Unmarshal(data, target)` and `Decode(target)` on a
`*json.Decoder` when the target can store a JSON number in an empty
interface, through pointers, maps, slices, arrays, exported struct fields
not tagged `json:"-"` and embedded structs, stopping at types with their own
`UnmarshalJSON` or `UnmarshalText`, and the same top-level function shows
that it reads integers from that target: it converts to an integer type a
`float64` type assertion on a value reached from the target's variable, a
variable assigned from such an assertion, or the binding of a `float64` type
switch case on one. A value is reached from a variable through address-of,
dereference, indexing, field selection, type assertion and parentheses, so
an integer conversion of an unrelated value does not tie to the decode. A
decoder on whose variable or field path, such as `c.dec`, the function calls
`UseNumber` is exempt. Test files are skipped.

## Use-Site Evidence

The first version accepted any `float64` assertion as evidence. Over the
corpus it reported five application sites, and four of them read small
numbers as floats on purpose: a payload version compared with a constant, a
carrier error code compared with 404, a delivery time type check and an
unrelated type switch in the same function. The fifth formats the float for
output. Requiring an integer conversion removes all five, because a
conversion to an integer type is where a rounded identifier becomes a wrong
identifier, while a float compared or formatted as a float is read as one.

## Near Misses

Each has a fixture: a decoder with `UseNumber`, including one held in a
struct field, a function that never converts a decoded number to an
integer, a float read only as a float, an integer conversion of a value
from a second, typed decode in the same function, a typed struct target, a
target type with its own `UnmarshalJSON`, a struct whose interface field is
unexported, a field tagged `json:"-"`, an embedded unexported non-struct,
and a test file.

## False-Positive Boundary

The rule does not follow numbers into other functions. It also searches a
field that a shallower field of the same name hides from `encoding/json`,
so such a struct can be reported though its interface field is never
filled; this is documented as a limitation.

## Frequency And Dogfood

A read-only run over the 12 modules in the application monorepo, the 139
golib modules and Glippy found no reports with the final contract. The
earlier, looser contract's five application hits are classified above.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load in
that checkout because of in-progress cross-module changes.

## Preset

The rule joins the `nursery` preset. Its evidence is a heuristic over one
function, and with no hits in the corpus it is preventive; it can move to
`suspicious` once it has reports to judge.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize `encoding/json` calls and target types. It
reads whole files, skips generated files, test files and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. `UseNumber` changes every number in the decoded value to
`json.Number`, which the code must then handle.
