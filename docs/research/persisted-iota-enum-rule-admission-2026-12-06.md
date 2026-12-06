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

Map keys are a known false negative, not a near miss: `encoding/json`
writes an integer map key as its number unless the key type has
`MarshalText`, so `map[Status]int` under a json tag stores the enum's
numbers too, and the rule does not follow keys.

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
- the postal app (1): component types in its canonical place form.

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
