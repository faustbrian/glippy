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

## 2026-12-13: JSON Map Keys By API

DEVELOP-7421. The map-key exemption followed `encoding/json/v2`, so a
key the v1 API writes as a number was not reported when its type had a
method only v2 honors. A probe built with Go 1.27.5 marshaled maps keyed
by integer types holding 1, through `json.Marshal` and
`json.NewEncoder(w).Encode` from `encoding/json`, which printed the
same, and through `encoding/json/v2`:

| Key type | v1 | v1, `nojsonv2` | v2 | v2 with v1 options |
| --- | --- | --- | --- | --- |
| no methods | `{"1":1}` | `{"1":1}` | `{"1":1}` | `{"1":1}` |
| `MarshalJSON` | `{"1":1}` | `{"1":1}` | `{"j":1}` | `{"1":1}` |
| `MarshalJSONTo` | `{"1":1}` | not built | `{"jt":1}` | `{"1":1}` |
| `MarshalText` on the pointer | `{"1":1}` | `{"1":1}` | `{"p":1}` | `{"1":1}` |
| `MarshalText` on the value | `{"t":1}` | `{"t":1}` | not run | not run |
| `AppendText` on the pointer | `{"1":1}` | `{"1":1}` | `{"q":1}` | `{"1":1}` |
| `AppendText` on the value | `{"a":1}` | `{"1":1}` | `{"a":1}` | `{"a":1}` |

"v2 with v1 options" passed `json.DefaultOptionsV1()` or
`json.CallMethodsWithLegacySemantics(true)` from `encoding/json` to the
v2 `Marshal`; both printed the same. The `MarshalJSONTo` type needs
`encoding/json/jsontext`, which a `nojsonv2` build cannot import.

The rule reports struct fields, not calls, so it needs evidence that
the v1 API writes the struct. A package-wide signal, any v1 encoder
call in the struct's package, reports correct code: a package that
migrates incrementally keeps v1 for other values while this struct is
written only through v2. The chosen signal is a v1 write of the struct
itself. A key of a field is judged by the v1 rules when the field's
package, in a non-test file, passes `Marshal` or `MarshalIndent` from
`encoding/json`, or `Encode` of its `Encoder`, an argument whose static
type reaches the field. Reaching follows pointers, slices, arrays, map
values and the struct fields v1 encodes. Those follow v1's field rules:
untagged embedded structs are flattened level by level, fields tagged
`json:"-"`, unexported non-embedded fields and unexported embedded
non-structs are skipped, and among fields with one JSON name the
shallowest wins, else the one shallowest field whose tag names it, else
none, as when a struct is embedded twice at one level. The legacy
encoder rejects a tag name that its `isValidTag` refuses, such as
`a'b`, and files the field under its Go name, so a struct being
flattened with such a name yields no fields, and its keys keep the v2
exemption in both builds. The walk stops
at a type with `MarshalJSON`, `MarshalJSONTo`, `MarshalText` or
`AppendText` on it or its pointer, including a method an unnamed struct
promotes from an embedded field, whose output it cannot see, and at a
type it already followed, so recursive types such as
`type Tree map[string]Tree` end.

Under the v1 rules a key is exempt only when its type has
`MarshalText` on the value, or `AppendText` on the value when the v1
API is built on v2. Map keys are never addressable, so how the struct
is passed does not matter. Every other field keeps the v2 exemption.

Such a call proves that the v1 API writes the keys as numbers, so the
report is correct whatever else the package does. A v2 call on the
same type does not stop it: the v1 output still depends on the
constants' order. That also makes the `encoding/json/v2` and
`github.com/go-json-experiment/json` calls irrelevant to the decision.

Whether the v1 API is built on v2 is read from the type information of
the imported `encoding/json`: the v2-based package declares
`DefaultOptionsV1`, and the legacy package of a build without the
jsonv2 experiment does not. A probe that refers to
`json.DefaultOptionsV1` passes `go vet` in the default Go 1.27.5 build
and fails with `undefined: json.DefaultOptionsV1` under
`GOEXPERIMENT=nojsonv2`. This follows the build the code is analyzed
with, so the legacy encoder's `AppendText` case is reported only in
such a build.

Missed cases remain: a value passed to the v1 API as an interface, such
as an `any` parameter, a write from another package, a struct reached
only through a type with a json method, a key in an embedded field,
v2 called with v1 options, and the encoders of other packages.

Fixtures, in a module whose packages share one payload of seven map
keys. `legacy` (`json.Marshal` of a one-payload array), `streaming`
(`json.NewEncoder(w).Encode(&p)`), `indented` (`json.MarshalIndent` of
a struct that embeds a pointer to an unexported struct holding a map of
slices of payload pointers and a pointer to itself) and `mixed`
(`json.Marshal` and v2 `Marshal` of the payload) report the plain,
`MarshalJSON`, `MarshalJSONTo`, pointer `MarshalText` and pointer
`AppendText` keys, and not the value `MarshalText` and value
`AppendText` keys. These report only the plain key: `unrelated` (v1
`Marshal` of a `map[string]int`, v2 `Marshal` of the payload), `hidden`
(v1 `Marshal` of structs holding the payload under `json:"-"`, in an
unexported field, behind `MarshalJSON` and in an embedded unexported
map type, and of an `any` parameter), `modern` (v2 only) and `decoded`
(v1 `Unmarshal` and `Decoder.Decode` of the payload). Loading `legacy`
with `GOEXPERIMENT=nojsonv2` also reports the value `AppendText` key.

`hidden` also passes v1 `Marshal` values of `map[string]Tree`-style
recursive types (`map`, slice, pointer and slice-of-pointer recursion),
which end; an unnamed struct embedding a `MarshalJSON` type beside a
`MarshalJSON` key field, which is not reported; a `MarshalJSON` key
field hidden by a shallower untagged field of the same JSON name, which
is not reported; an embedded struct with a name tag, written as its own
object, whose key field is reported beside an outer field with the same
JSON name; a tagged key field that wins over an untagged one at the same
depth, which is reported, while the untagged one is not; two tagged
fields that tie, and a field of a struct embedded twice at one level,
neither reported; a key field shadowed under `nojsonv2` by a field
whose tag name `a'b` the legacy encoder rejects, not reported; a
finding on `a, B` anchored and labelled at `B`; and unexported fields
under `json` and `db` tags, no longer reported for any tag because the
standard library and the common encoders do not write them. A tool
that does, such as tinylib/msgp with `-unexported`, is a missed case.

Counterfactuals, each failing the fixtures: judging every field of a
package with a v1 call by the v1 rules; keeping the v2 exemption
everywhere; matching v1 methods on the pointer; accepting value
`AppendText` regardless of the build; rejecting it in every build;
dropping `Encode`, `Marshal` or `MarshalIndent`; counting any
`encoding/json` call; following `json:"-"` fields, unexported fields
or embedded non-struct types; skipping unexported embedded structs;
looking through types with json methods; and not following pointers,
slices, arrays or map values. For the review fixes: no type memo hangs;
dropping the promoted-method stop, letting every same-name field win,
ignoring tags or depth in the tie break, marking a struct visited
within its own level, flattening a tagged embedded struct, skipping
unexported embedded structs, following unexported embedded non-structs
or `json:"-"`, checking unexported fields, accepting rejected tag
names, refusing punctuation or letters in tag names, and anchoring on
the first name each fail the fixtures.

A read-only run of persisted-iota-enum over the Golib modules and nine
private application modules found 14 findings, the same as main, with
no new or dropped finding.

## 2026-12-13: Unexported Embedded Fields

DEVELOP-7451. `check` skipped a tagged field with no exported name only
when the field had names, so `type S struct { level "json:\"level\"" }`,
which embeds the unexported iota type `level`, was reported as a json
tag stored as a number. Neither JSON API writes that field. The v1
encoder's `typeFields` skips an embedded field whose name is unexported
when its type, after removing one pointer, is not a struct. The v2
encoder's `makeStructFields` refuses an unexported field unless it is
an embedded struct, so `Marshal` fails instead of writing a number.
`encoding/xml` skips only unexported fields that are not embedded, so
it writes the field as its number.

The rule now leaves such a field out under the json key only. An
embedded field's name is the name of its type or alias, after removing
one pointer, so the check reads the identifier in the field's type
expression. A qualified type from another package is always exported.
The struct condition needs no code: the rule asks only about defined
integer types, which are never structs.

A new fixture embeds `level` and `*level` under a json tag, and an
unexported alias of the exported `Kind` under a json tag; none are
reported. It reports `level` under a tag with both json and xml keys as
an xml finding, the exported `Kind` and `*Kind` and the imported
`model.Status` under json tags, and the named field `Level level` under
a json tag.

Counterfactuals, each failing the fixture: dropping the guard; applying
it to every key, which loses the xml finding; dropping the exported
check; not removing the pointer; treating a qualified type as
unexported; and applying it to fields with names.

Review follow-up. The map-key branch did not call the guard, so an
embedded alias of a map, `keys` for `map[level]string`, or `*keys`, was
still reported for its keys. A generic alias instance, such as
`lvl[int]` for `type lvl[T any] = level` or `*vec[level]` for
`type vec[T any] = []T`, is an index expression rather than an
identifier, so the guard missed it. Go 1.27.5 accepts each of these
embeddings; both JSON APIs write `{}` for them, while `encoding/xml`
writes `lvl[int]` and `*vec[level]` as numbers. The guard now also
covers map keys under the json key and strips the type arguments after
the pointer. New fixtures leave out `keys`, `*keys`, `lvl[int]`,
`*vec[level]` and `pair[level, string]`, and report the exported
`*Vec[level]` and, for its keys, `Pair[level, string]`.

Counterfactuals, each failing the fixture: dropping the map-key guard,
and not stripping an index or an index-list expression.
