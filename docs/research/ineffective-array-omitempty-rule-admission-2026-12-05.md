# Ineffective Array Omitempty Rule Admission, 2026-12-05

## Defect

`encoding/json` omits a field tagged `omitempty` only when its value is
empty: false, 0, a nil pointer or interface, or an array, slice, map or
string of length zero. An array's length is part of its type, so a field of
type `[N]T` with `N` greater than zero is never empty and the tag never
omits it:

```go
type Record struct {
	Digest [32]byte `json:"digest,omitempty"` // a zero digest is still sent
}
```

The candidate came from DEVELOP-6615, which asked for `omitempty` checks on
fields that can never be empty.

## Sources

The `encoding/json` documentation for `Marshal` ("The 'omitempty' option
specifies that the field should be omitted from the encoding if the field has
an empty value, defined as false, 0, a nil pointer, a nil interface value,
and any array, slice, map, or string of length zero") and for `omitzero`.

## Existing Coverage

The ticket's other case, `omitempty` on a field whose type has a struct
underlying type, including `time.Time` and named non-struct types with a
struct underlying type, is covered: the `omitzero` analyzer that `modernize`
adapts from golang.org/x/tools v0.53.0 reports it in every file whose Go
version is 1.24 or later, which is every file Glippy supports. That analyzer
suppresses its diagnostics in packages whose comments mention
`+kubebuilder:`, because Kubebuilder gives `omitzero` its own meaning. A
read-only run of `modernize` over the corpus below reported 15 such fields,
in `go-idempotency`, `go-queue-control-plane`, `go-authorization`,
`go-analysis`, `go-http-client`, `go-feature-flags` and Glippy's own
`internal/report`.

`omitzero` does not check arrays, and no other Glippy rule, `go vet` analyzer
or Staticcheck check does.

## Contract

The rule reports the tag of an exported struct field, in any struct type,
whose `json` key's options include `omitempty` and whose type has an array
underlying type of length greater than zero. Unexported fields are skipped,
because `encoding/json` ignores them whatever their tags say.

## Near Misses

Each has a fixture: a zero-length array, a slice, an untagged array, an array
tagged `omitzero`, an array whose `omitempty` is on an `xml` key, and an
unexported array field.

## False-Positive Boundary

None: a non-empty array is never empty, so the option never has an effect.

## Frequency And Dogfood

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy found no reports, so the rule is preventive.
`go-identity/oauth`, `go-identity/reference` and `go-passkey` did not load
in that checkout because of in-progress cross-module changes.

## Preset

The rule joins the `suspicious` preset: the tag states an intent the encoder
never carries out.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the field's underlying type. It reads whole files,
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None. Dropping the option changes nothing, while `omitzero`, a pointer or a
slice each change the encoding, and which one fits is a program decision.
