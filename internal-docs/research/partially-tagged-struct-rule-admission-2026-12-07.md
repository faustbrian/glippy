# Partially Tagged Struct Rule Admission, 2026-12-07

## Candidate

Row B25 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
which the [expert guidance survey](go-expert-guidance-2026-12-04.md)
deferred "until typed". This record admits `partially-tagged-struct` as a
restriction rule.

```go
type Order struct {
	ID    string `json:"id"`
	Total int
}
```

Once some fields of a struct carry a `json` tag, the struct has an agreed
encoded form. An exported field without the tag gets a name derived from
its Go name (the name itself for `json`, `xml` and `toml`, its lowercase
for `yaml`), so it is
spelled differently from its neighbours and renaming it changes the format.

## Existing Coverage

`untagged-marshaled-field` (restriction) requires a tag on every exported
field of a struct that reaches a `json`, `xml`, `yaml`, `toml`,
`mapstructure` or `sqlx` call in the module, including structs reached
through its fields. This rule differs in two ways: it needs no codec call,
so it also covers types encoded by another package or through an
interface, and it reports only structs whose author already tagged some
field for that codec, which is the narrower and more certain sign that the
missing tag is an oversight.

## Contract

Syntax is enough, so the rule needs no type information. For each of the
`json`, `xml`, `yaml` and `toml` keys, it reports every exported,
non-embedded field that lacks the key while another field of the same
struct has it with a name, once per field, naming every key it lacks, with each key's
first tagged field as a related location. A tag that does not name its field, such as `json:",omitempty"` or
`json:"-"`, does not show that the struct has an agreed encoded form, so
it never triggers a finding, but it counts as a tag for its own field.
Embedded fields are neither reported nor needed, because the codecs inline
an untagged embedded struct on purpose. Unexported fields are ignored, and
so are their tags, which never trigger a finding.
An untagged `XMLName` field is not reported for `xml`, because
`encoding/xml` names the element from its value or the type, not from the
field name.

Positives with fixtures: a field after a tagged one, several names in one
field, a field missing two keys, a field whose neighbour has only one of
two keys, and an anonymous struct. Near misses: unexported and embedded
fields, a `json:"-"` field, a struct with no tags, a struct whose only
untagged field is unexported, a struct whose only named tag is on an
unexported field, a struct whose only tags are
`json:",omitempty"` and `json:"-"`, an untagged `XMLName` beside `xml`
tags, and a struct tagged only for an unrelated
key (`db`).

## Frequency And Classification

A capped, read-only run over the golib `go-*` modules and applications A–D
of the external application codebase first reported 236 findings. Most came
from structs that tag only some fields with `json:",omitempty"` to keep
their Go names on purpose, and one from an `XMLName` field; both are now
excluded, as above, as are tags on unexported fields. The final run
reports 13 findings, 10 in the applications and 3 in golib, 12 of them in
tests: anonymous structs that
decode a response by Go name, which `encoding/json` matches without regard
to case, and fixtures that test untagged fields on purpose. The one
production finding is a YAML manifest field that the decoder's default
lower-cased name happens to match. All are correct by the contract and none
is a defect. One golib module did not load because of a type error in its
tests.

## Presets

A struct that is never encoded but tags some fields is reported, and a
field may keep its Go name on purpose, so the rule is a restriction rule.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax and visits struct types. It skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None: the encoded name is a format decision.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
