# Promoted JSON Marshaler Rule Admission, 2026-12-05

## Defect

Embedding a type promotes its methods. When the embedded type implements
`json.Marshaler` or `encoding.TextMarshaler`, most often `time.Time`,
`encoding/json` finds the promoted method on the outer struct and encodes
only the embedded value, silently dropping every other field:

```go
type Event struct {
	time.Time
	Name string `json:"name"`
}
// json.Marshal(Event{...}) == "\"2026-12-05T10:00:00Z\""
```

Decoding through a promoted `UnmarshalJSON` or `UnmarshalText` fills only
the embedded value in the same way. The candidate came from a comment on
DEVELOP-6615.

## Sources

The `encoding/json` documentation on `Marshaler`, `TextMarshaler` and the
corresponding unmarshal interfaces, and the Go specification on method sets
of struct types with embedded fields.

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports a promoted
marshaler. `unsupported-marshal` and `marshal-without-exported-fields` model
the same encoder but report other mistakes.

## Contract

For each named struct type declared in a file, the rule looks up, on the
pointer type and per side, the method `encoding/json` prefers: `MarshalJSON`
then `MarshalText` for encoding, `UnmarshalJSON` then `UnmarshalText` for
decoding. When that method is promoted from an embedded field rather than
declared on the struct, and the struct has another field `encoding/json`
would encode, exported or with a `json` tag other than `-`, the rule reports
the embedded field once, naming every promoted method.

## Near Misses

Each has a fixture: a struct that declares both methods itself, a struct
whose only field is the embedded one, a struct whose other fields are
unexported, untagged or tagged `json:"-"`, a named field of type `time.Time`,
two embedded fields whose `MarshalJSON` methods are ambiguous and so not
promoted, and an embedded type whose `MarshalJSON` only returns an error.

## Guard Methods

The first run reported three structs in `go-passkey` that embed a request
type whose `MarshalJSON` returns `ErrPrivateValue`. Those methods are guards
that refuse to serialize private values, and the outer specifications are
documented as unredacted private projections, so the promotion is the
intended outcome. A promoted method declared in the analyzed package whose
body only returns an error is therefore exempt.

## False-Positive Boundary

The rule does not prove that the struct is ever encoded as JSON, so a type
used only with encoders that ignore these methods is still reported. A
deliberate whole-value encoding through an embedded type is rare enough to
suppress with a reason.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found three reports before the guard exemption, all the
`go-passkey` guards above, and none after it. The rule is preventive.

## Preset

The rule joins the `suspicious` preset: a struct with encoded fields that
encodes as only its embedded value is almost always a mistake.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for method sets. It reads whole files, skips generated
files and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

None. Naming the field changes the struct's API and its encoding, and
declaring the method on the outer type is a design decision.
