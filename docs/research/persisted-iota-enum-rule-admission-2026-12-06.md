# Persisted Iota Enum Rule Admission, 2026-12-06

## Defect

A defined integer type whose constants are numbered with `iota` is written
out as its number by `encoding/json`, `encoding/xml`, YAML, TOML, BSON,
msgpack and `database/sql` drivers:

```go
type Status int

const (
	Pending Status = iota
	Shipped
)

type Order struct {
	Status Status `json:"status"`
}
```

Inserting `Packed` between `Pending` and `Shipped` renumbers `Shipped` from
1 to 2. Every row, message, cached payload or signed document written
before the change now reads back as a different value, and nothing fails to
compile or, usually, to test. This is DEVELOP-6607's first candidate, part
of DEVELOP-6600.

## Existing Coverage

No Glippy rule reported this. `missing-enum-switch-case` and
`missing-enum-map-key` check exhaustiveness, `invalid-struct-tag` checks tag
syntax and `unsupported-marshal` checks encodable types. None looks at how
an enum's numbers are assigned.

## Contract

The rule reports a struct field whose tag has a `json`, `xml`, `yaml`,
`toml`, `db`, `bson` or `msgpack` key, when the field's type, after
removing pointers, slices, arrays and map values, is a non-generic defined
integer type that:

- is declared in the field's own module, in a package the load includes
  with syntax (the field's package or one of its dependencies);
- has at least two constants declared in its package, at least one of whose
  value expression uses `iota`, directly or through implicit repetition;
- has no method, on the type or its pointer, that changes how that key's
  encoder writes it: `MarshalJSON` or `MarshalText` for json, `MarshalXML`,
  `MarshalXMLAttr` or `MarshalText` for xml, `MarshalYAML` or `MarshalText`
  for yaml, `MarshalTOML` or `MarshalText` for toml, `Value` for db,
  `MarshalBSONValue` for bson, and `MarshalMsgpack`, `EncodeMsgpack`,
  `MarshalBinary` or `MarshalText` for msgpack, which vmihailenco/msgpack
  v5 honors on the value and its pointer.

A tag value of exactly `-` omits the field and is not reported; `-,` names
the field `-` and is. One finding is reported per field, for the first
matching key, at the field name. Test files are not checked. The rule is a
package rule with dependency syntax, so the enum can live in another
package of the module.

## Near Misses

Each has a fixture: constants with explicit values, string enums, a type
with a single constant, a type with `MarshalText` under a json tag (but
reported under a db tag, where only `Value` matters), a type with `Value`
under a db tag, a type with `MarshalBinary` under a msgpack tag (but
reported under a json tag), a type with `MarshalText` under a msgpack tag, `json:"-"`, untagged fields, tags with no
encoding key, an enum from another module, and test files.

Map keys under a json tag are reported since 2026-12-13; see the section
of that date.

## False-Positive Boundary

A field encoded only for a short-lived purpose, such as a debug dump, does
not outlive the code, and renumbering it is harmless. The rule cannot see
how long encoded bytes live. Fields whose type is encoded by name through a
helper, rather than a method on the type, are also reported.

## Frequency And Classification

A read-only run over the Go modules under the application monorepo's
`apps` and `~/Developer/golib` (263 modules):

```sh
glippy lint --only=persisted-iota-enum --reporter=short ./...   # in each module directory
```

found 14 reports, all in production code:

- go-audit's canonical record (3): `Outcome`, `ActorKind` and
  `IntegrityAlgorithm` are encoded into the canonical JSON that the audit
  integrity chain hashes. Reordering their constants would change the
  digests of new records and the meaning of stored ones.
- go-identity (5): a command journal result stored in PostgreSQL, a
  feature operation description, an API key profile and a diagnostic
  coverage export.
- go-settings (2): the import and export file format and its runtime view.
- go-scheduler (2): schedule policies in the HTTP API's JSON.
- go-cli (1): argument cardinality in the generated command manifest.
- an application (1): component types in its canonical place form.

Every report is a value that is stored or sent with its number today; none
is wrong yet, because no constant has been inserted. None was filed as a
defect.

## Preset

The rule joins the opt-in `restriction` preset. Its reports are soundly
preventive, but none is a present defect, and freezing numbers across 14
existing types is a deliberate choice a code base makes for itself.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and dependency syntax. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions on the field.

## Fix

None. Freezing the current numbers and switching to names are both valid,
and only the second changes what is written.

## Compatibility

This is a new rule in the `restriction` preset, which no profile enables,
so it is a minor change.

## 2026-12-13: JSON Map Keys

DEVELOP-6723 item C14 listed JSON map keys as a missed case. The rule
now reports a field under a `json` tag whose type, through pointers,
slices, arrays and map values, contains a map whose key is an iota enum
of the field's module:

```go
type Order struct {
	Counts map[Status]int `json:"counts"`
}
```

`encoding/json` writes an integer map key as its decimal number, so the
stored keys change meaning when a constant is inserted or reordered. The
message names the key: "field Counts is encoded under its json tag with
Status map keys written as numbers".

The exemption differs from field values, and between the two
`encoding/json` APIs. A probe built with Go 1.27.5 marshalled maps keyed
by six integer types with `json.Marshal` from `encoding/json` (v1) and
from `encoding/json/v2`, and printed:

| Key type | v1 | v2 |
| --- | --- | --- |
| no methods | `{"1":1}` | `{"1":1}` |
| `MarshalJSON` | `{"1":1}` | `{"j":1}` |
| `MarshalJSONTo` | `{"1":1}` | `{"jt":1}` |
| `MarshalText` on the pointer | `{"1":1}` | `{"p":1}` |
| `MarshalText` on the value | `{"t":1}` | `{"t":1}` |
| `AppendText` only | `{"a":1}` | `{"a":1}` |

`encoding/json/v2` is generally available in Go 1.27 and copies keys
into addressable values, so it honors pointer methods. A build with
`GOEXPERIMENT=nojsonv2` cannot import `encoding/json/v2`, and its v1
output matched the v1 column. Since a type can be written through either
API, a key type is not reported when the type or its pointer has
`MarshalText`, `AppendText`, `MarshalJSON` or `MarshalJSONTo`. Through
the v1 API, `MarshalJSON`, `MarshalJSONTo` and a pointer `MarshalText`
still leave the key a number, which is a missed case.

Keys are followed only under the `json` tag. The other encoders treat
integer keys in their own ways, which this change does not verify. A key
that is a pointer, a string kind, an enum from another module, a type
with a single constant, or a type with explicit values is not reported,
and neither is a field tagged `json:"-"`.

Fixtures. Positives: a key with no methods; a key of a map nested in a
slice and in a map value, from another package of the module; a key
named through an alias; a pointer to a map; and a field tagged
`json:",omitempty"`. Near misses: keys with `MarshalJSON` (whose value
field next to it is not reported either), with `MarshalText` on the
pointer, with `MarshalText` on the value and with `AppendText` only; the
same enum key under a `yaml` tag; `json:"-"`; a string key; an
explicit-value key; a single-constant key; and a pointer key. The
existing `map[Kind]string` fixture, which was a near miss before, is now
a positive. Dropping key following, narrowing the exemption to the v1
`MarshalText` rule, dropping `AppendText` from it, and ignoring
`json:"-"` each fail the fixtures.

## 2026-12-13: JSON Field Value Methods

DEVELOP-7401. A field value under a `json` tag was exempt only when its
type or pointer had `MarshalJSON` or `MarshalText`. Go 1.27 also writes
a value by name through `AppendText` and `MarshalJSONTo`, so a type with
only one of those was reported although it is not stored as a number.

A probe built with Go 1.27.5 marshaled a struct whose four fields used
four iota-style integer types, each with one method, holding 1. It
called `json.Marshal` from `encoding/json` (v1) and from
`encoding/json/v2`, once on the struct value and once on its pointer:

| Method | v1 value | v1 pointer | v2 value | v2 pointer |
| --- | --- | --- | --- | --- |
| `AppendText` on the value | `"name"` | `"name"` | `"name"` | `"name"` |
| `AppendText` on the pointer | `1` | `"name"` | `"name"` | `"name"` |
| `MarshalJSONTo` on the value | `"name"` | `"name"` | `"name"` | `"name"` |
| `MarshalJSONTo` on the pointer | `1` | `"name"` | `"name"` | `"name"` |

The v1 API honors a pointer method only when the field is addressable,
which it is when the struct is marshaled through a pointer. The v2 API
honors it either way. With `GOEXPERIMENT=nojsonv2`, `encoding/json/v2`
and `encoding/json/jsontext` cannot be imported, and the v1 API printed
`1` for `AppendText` on the value and on the pointer, through either
call.

Since a type can be written through either API, the `json` method list
is now `MarshalJSON`, `MarshalJSONTo`, `MarshalText` and `AppendText`,
matched on the type or its pointer as before. Two cases still write a
number and are not reported, which is a missed case: a pointer method
reached through the v1 API on a non-addressable struct, and the legacy
v1 encoder in a build with `GOEXPERIMENT=nojsonv2`, which ignores
`AppendText` and `MarshalJSONTo`. The other tags keep their lists; this
change does not verify `AppendText` for them.

This corrects the 2026-12-06 map-key entry, which says the
`GOEXPERIMENT=nojsonv2` output matched the v1 column. A probe of
`json.Marshal` on maps keyed by an `AppendText`-only type printed:

| Key type | v1, default build | v1, `nojsonv2` |
| --- | --- | --- |
| `AppendText` on the value | `{"a":1}` | `{"1":1}` |
| `AppendText` on the pointer | `{"1":1}` | `{"1":1}` |

So the legacy v1 encoder writes an `AppendText`-only key as its number,
and the default v1 API does the same for a pointer `AppendText`. Both
are missed cases; the exemption is unchanged because v2 writes these
keys as text.

Fixtures. Near misses under a `json` tag: `AppendText` on the value and
on the pointer, `MarshalJSONTo` on the value and, through a slice, on
the pointer. Positives: the `AppendText` value type and the
`MarshalJSONTo` pointer type under a `db` tag, so the exemption stays
specific to `json`. Dropping `AppendText` from the list reports both
`AppendText` fixtures, and dropping `MarshalJSONTo` reports both
`MarshalJSONTo` fixtures.
