# Encoding Tag Option Rule Admission, 2026-12-07

## Defect

encoding/json reads only the options it knows from a `json` struct tag and
silently ignores the rest. A misspelled `omitEmpty`, an option written in
single quotes, or `string` on a field that is not a boolean, number or
string, or a pointer to one, changes nothing: the field encodes and decodes
differently from what its tag says, and no error is returned. encoding/xml
is stricter: an option combination such as `attr` with `innerxml`, a
namespace without a name, a trailing `>`, a `>` chain on an attribute, or a
name that differs from the `XMLName` of the field's type makes every
Marshal and Unmarshal of the type fail. A tag key written twice, such as
`json:"a" json:"b"`, keeps only the first value, because
`reflect.StructTag.Get` stops at the first match.

Staticcheck reports all of these as SA5008. This record is part of
DEVELOP-6525 and DEVELOP-6729: `invalid-struct-tag`, the adapted go vet
structtag analyzer, covers only tag syntax and json or xml tags on
unexported fields, so the parity table marked SA5008 partial.

## Sources

- encoding/json documentation of struct tag options (`omitempty`,
  `omitzero`, `string`), and `encoding/json/v2`'s tag grammar, which
  Staticcheck v0.8.2 copies in `staticcheck/sa5008/jsonv2.go`.
- encoding/xml's `structFieldInfo` in `typeinfo.go`, which Staticcheck
  copies in `staticcheck/fakexml`.
- `reflect.StructTag.Lookup` for the tag key syntax.
- Staticcheck v0.8.2 `staticcheck/sa5008` and its testdata.

## Contract

`encoding-tag-option` is a types-tier rule on struct types. For each
field tag that parses as `key:"value"` pairs it reports:

- a key that appears more than once, except `choice`, `optional-value` and
  `default` in a package that imports `github.com/jessevdk/go-flags`, which
  allows them to repeat;
- for the first `json` value of an exported or embedded field, outside the
  encoding/json packages: a malformed name or option, an option that is
  unknown, misspelled or needlessly quoted, a duplicate option, `string`
  on a type whose terms are not booleans, numbers or strings, or pointers to
  them, a `case` or `format` option without a valid value, `format` that is
  not last, `inline` together with `unknown`, and a name of `-` followed by
  options;
- for the first `xml` value of a field encoding/xml reads: every error
  encoding/xml's `structFieldInfo` returns, and an unknown or duplicate
  option. encoding/xml skips `xml:"-"`, unexported fields that are not
  embedded, and embedded structs or pointers to structs, whose own fields
  it reads instead, so those tags are not checked.

Tags are read from the type checker, so a tag written as an interpreted
string literal is checked like a raw one.

A tag with several problems gets one finding per problem, at the tag.
Malformed tag syntax and json or xml tags on unexported fields are left to
`invalid-struct-tag`, so the two rules never report the same problem.

## Fixtures

`internal/rulecatalog/encoding_tag_option_test.go` carries Staticcheck's
CheckStructTags, CheckStructTags2 and generics fixtures, minus the cases
`invalid-struct-tag` reports, and further json, xml and type-parameter
shapes. Every fixture line matches Staticcheck v0.8.2's SA5008 output line
for line, except three lines that only `invalid-struct-tag` reports (an
unexported field with a json tag and two tags whose values do not unquote)
and the intended differences listed under the false-positive boundary.
Near misses cover options only encoding/json/v2 understands, a boolean or
string field with `string`, a pointer to a stringable type parameter, a
type parameter behind a pointer with no type terms, constraints whose
intersection is stringable (a number set narrowed to `~int | ~float64`,
the nested `Ordered` and `ID` constraint shapes, and tilde and exact terms
in both orders), `json:"-,"`, xml tags on a `-`
field, on an unexported field and on embedded structs, a namespace that
contains a comma, a plain struct and a struct whose `XMLName` tag is
malformed as the field type, an unterminated tag value, and repeated
go-flags keys in a package that imports go-flags. A tag written as an
interpreted string literal, and `string` on `*any`, `*error` and `any`
fields, are positives.

## False-Positive Boundary

Every report is a tag that encoding/json does not apply as written or that
makes encoding/xml return an error, or a repeated key whose second value is
never read. Options that only encoding/json/v2 understands, such as
`inline`, `unknown`, `case` and `format`, are accepted as Staticcheck
accepts them, although encoding/json v1 ignores them; reporting them would
flag code written for v2. For a type parameter, the terms come from
its normalized type set (`internal/typeset.Terms`), which flattens nested
unions and intersects embedded elements as the type set rules require, so
`x/exp/constraints`-style `Ordered` and `interface{ Integer; ~int64 }`
are near misses; every remaining term must accept `string`. Any other
type, an interface included, is its own single term, so `*any`, `*error`
and `any` fields with `string` are reported; Staticcheck misses the two
pointers. A constraint with more than 100 terms
exceeds the type-set bound and is treated as unrestricted, so `string` on
it is reported directly and accepted behind a pointer. A type parameter
behind a pointer with no type terms is accepted, as in Staticcheck.

`json:"-,"` is accepted, because encoding/json documents it as naming the
field `-`; Staticcheck reports it twice. A name of `-` followed by other
options, and any other trailing comma, are reported, because
encoding/json/v2 rejects them. xml tags that encoding/xml never reads are
not checked, although Staticcheck checks them, and xml options are read
after the namespace, as encoding/xml reads them, so a namespace that
contains a comma is not an unknown option. These are the only places the
rule reports less than Staticcheck, each checked against v0.8.2. It
reports tags Staticcheck misses: a tag written as an interpreted string
literal, and `string` on a pointer to an interface.

## Hit Run

A read-only run over the 12 Go modules of the external application
codebase and the 253 golib modules under `go-*` reported nothing, and
every module loaded. A probe module with `json:"a,omitEmpty"` is reported
by the same command, so the empty result is not a configuration error.
The checked tags are already valid, which is consistent with Staticcheck
having run SA5008 on the same code until it was replaced.

## Preset

`correctness`: every report is a tag the encoders ignore or reject, or a key
whose second value is unread, so each one changes behaviour from what the
tag says.

## Compatibility

A new rule in the default preset, shipped in a minor release. Projects that
waived SA5008 with `//lint:ignore SA5008` keep the waiver, because the
suppression mapping now maps SA5008 to both rules.

The rule and `unsupported-marshal` share one port of encoding/xml's
`structFieldInfo` in `internal/rules/xml_tag.go`. It returns encoding/xml's
error messages, which this rule reports and `unsupported-marshal` treats
only as a tag error. The rules read the XMLName tag of a field's type with
their own tag lookups, so a malformed tag there behaves as before for each.

## Cost

One walk of each struct type's fields and a parse of each tag, plus a
lookup of the `XMLName` field of a named element's type. No control flow
or SSA.
