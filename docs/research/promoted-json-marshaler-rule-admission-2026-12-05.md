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
would encode, the rule reports the embedded field once, naming every
promoted method. A field counts as encoded when it is exported and not
tagged `json:"-"`, when it is an embedded struct, possibly through a
pointer, with such a field at any depth, or when it is an exported embedded
non-struct. Unexported fields count even when tagged, because
`encoding/json` ignores them. Test files are checked, because a promoted
marshaler in a fixture type hides fields from the test's assertions too.

## Near Misses

Each has a fixture: a struct that declares both methods itself, a struct
whose only field is the embedded one, a struct whose other fields are
unexported, including a tagged unexported field, or tagged `json:"-"`, a
struct whose other embedded field is a `sync.Mutex`, a named field of type
`time.Time`, and two embedded fields whose `MarshalJSON` methods are
ambiguous and so not promoted. An embedded struct with an exported field
and a nested embedded struct with one are positives.

## Guard And Redaction Methods

The first run reported three structs in `go-passkey` that embed a request
type whose `MarshalJSON` returns `ErrPrivateValue`. Those methods are guards
that refuse to serialize private values, and the outer specifications are
documented as unredacted private projections, so the promotion is the
intended outcome. A promoted method declared in the analyzed package is
exempt when its body is a single return whose error is provably non-nil, a
package-level error variable, `errors.New` or `fmt.Errorf`, and whose other
result, if any, is `nil`. A method that returns a value it computed, or an
error that may be `nil`, is not a guard: the `Money` and `Invoice` fixtures
show both still reported. Methods of generic types are matched through
their origin.

The second run reported four structs in
`mono/apps/rate/internal/rate/request`, in `account.go` and `snapshot.go`,
that embed `redactedDiagnostics`, whose
`func (redactedDiagnostics) MarshalJSON() ([]byte, error)` returns the
encoding of a fixed redaction marker. Encoding only the marker is the
purpose: the outer credential types must never encode their fields. A
`MarshalJSON` or `MarshalText` declared in the analyzed package with an
unnamed or blank receiver and a single return statement cannot depend on
the value, so it is exempt as a redaction placeholder.

## False-Positive Boundary

The rule does not prove that the struct is ever encoded as JSON, so a type
used only with encoders that ignore these methods is still reported. A
deliberate whole-value encoding through an embedded type that is neither a
guard nor a placeholder is rare enough to suppress with a reason.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found three reports with the first contract, all the
`go-passkey` guards, and four with the second, all the `rate` redactions
above. With the final contract it found none, so the rule is preventive.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load
in the final run because of in-progress cross-module changes; the
`go-passkey` guards were classified from the first run.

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
