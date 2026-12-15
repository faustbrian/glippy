# Untagged Marshaled Field Rule Admission, 2026-12-07

## Defect

encoding/json, encoding/xml, gopkg.in/yaml.v3, BurntSushi/toml,
mapstructure and sqlx all fall back to the Go field name when an
exported field has no tag for them. The encoded or stored name then
follows Go naming rather than an agreed format, and renaming the Go
field silently renames the wire or column name. The musttag linter
reports a struct passed to one of these codecs when any exported field
it reaches lacks that codec's tag. This ports it for DEVELOP-6745.

## Existing Coverage

`marshal-without-exported-fields` reports structs with no exported
fields at all, and `changed-wire-tag` compares tags against a committed
contract. Neither requires tags to exist.

## Contract

The types-tier rule reports a direct call to one of musttag's built-in
codec functions, with musttag's argument positions:
`encoding/json` Marshal, MarshalIndent, Unmarshal, Encoder.Encode and
Decoder.Decode; the same in `encoding/xml` plus EncodeElement and
DecodeElement; `gopkg.in/yaml.v3` Marshal, Unmarshal, Encoder.Encode
and Decoder.Decode; the `github.com/BurntSushi/toml` decoders and
Encoder.Encode; the `github.com/mitchellh/mapstructure` decoders; and
the `github.com/jmoiron/sqlx` Get, Select and StructScan functions and
methods, which read `db` tags. A vendored copy of any of these packages
counts as the original.

From the argument's static type the rule follows pointers, arrays,
slices and map values into structs. An anonymous struct is always
inspected; a named struct only when it is declared in the module being
checked, because tags on other modules' types cannot be changed there.
Every exported field must have the codec's tag. An embedded field needs
no tag, but the struct it embeds is inspected. For json, xml, toml and
db that includes an unexported struct embedded by value, whose exported
fields those codecs promote; mapstructure needs `,squash` and yaml.v3
`,inline` to do that, so there it is left alone. An unexported struct
embedded through a pointer is skipped, although encoding/json encodes
its fields, because decoding into it fails and the rule does not tell
encoding from decoding apart; a field
tagged `"-"` is skipped together with its type. Type aliases are
resolved first. A type whose value or pointer method set
has the codec's own method, MarshalJSON or UnmarshalJSON for json, the
XML and YAML equivalents, UnmarshalTOML, Scan for sqlx, or MarshalText
or UnmarshalText where musttag accepts them, is skipped. The finding
names the first untagged field and the struct that declares it.

To know the module, the types tier now records each package's module
path on its rule context.

## Fixture

The catalog fixture runs musttag v0.14.0's own `tests` and `builtins`
testdata, with stub modules for yaml, toml, mapstructure and sqlx, and
reports exactly its 91 marked lines. The custom-function cases are
left out, because the rule has no option for custom functions. Further
cases cover a tagged struct with `-`, unexported and embedded fields, a
struct from another module, a slice of one, a struct from another
package of the same module, an embedded untagged struct, a method
expression, an alias of a struct and of an anonymous struct, an
unexported struct embedded by value, by pointer and with `"-"`, the
same struct decoded by mapstructure with and without `,squash`, an
interface argument and an explicit `any` conversion, a
type that only decodes itself, a map key, and a function value.

## Differences From musttag

- musttag skips identifiers that the file's own scope does not resolve,
  such as a package-level variable declared in another file. This rule
  checks them, since the type is known.
- A method expression such as `(*json.Encoder).Encode(encoder, value)`
  is read past its receiver argument; musttag reads the receiver and
  misses the value.
- For json, xml, toml and db, the exported fields of an unexported
  struct embedded by value are inspected, because those codecs encode
  them; musttag skips every unexported field.
- Self-encoding types are recognised by method name, as glippy's other
  codec rules do, rather than by interface satisfaction; go vet checks
  the signatures.
- There is no option for custom functions.

## False-Positive Boundary

Every report is a real untagged field, but encoding by Go field name is
legitimate Go, for example for a test's throwaway payload or an
internal cache whose format nobody else reads. That is why the rule is
opt-in.

## Preset

`restriction`, as the ticket proposes: correct but noisy wherever field
names are acceptable as the format.

## Tier, Generated Files, Versions, And Suppressions

Types tier on calls. It skips generated files, supports Go 1.25 and
later, and honours ordinary suppressions.

## Fix

None. Choosing the encoded name is a format decision.

## Frequency, Cost, And Dogfood

A capped, read-only run over the ten application modules of the external
application codebase and the 253 golib module directories, 263 modules
in all, with every module loading, found 883 reports in 60 modules: 133
in the applications and 750 in golib, 232 of them in test files. 677
are json.Marshal calls, 141 json.Unmarshal, 60 json.Decoder.Decode, four xml calls and
one json.Encoder.Encode; 332 name a field of an anonymous struct. Every report
is a real untagged field, and none is a defect: these packages accept
Go field names as their encoding, or build throwaway payloads in tests.
That noise level is why the rule is opt-in.

Each codec call costs one walk of the argument's reachable struct
fields, with a visited set for recursive types.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release.
