# Embedded Field In Exported Struct Rule Admission, 2026-12-07

## Candidate

The [expert guidance survey](go-expert-guidance-2026-12-04.md) records
"Avoid embedding in exported structs" from the
[Uber style guide](https://github.com/uber-go/guide/blob/master/style.md#avoid-embedding-types-in-public-structs)
and 100 Go Mistakes #10, and did not prototype it because it is an API
design choice with high expected false positives. The audit of dropped work
(row B24, DEVELOP-6714) puts it in the restriction preset instead. This
record admits `embedded-field-in-exported-struct`.

## Existing Coverage

The pedantic rule `embedded-mutex` reports an embedded `sync.Mutex` or
`sync.RWMutex` in any struct. This rule also reports such a field when the
struct is exported; the two messages explain different hazards.

## Contract

The rule reports each embedded field of an exported struct type declared
at package level, outside package main and test files, whether the
embedded type is a value or a pointer, local or imported, a struct or an
interface. Alias declarations, unexported types and types declared inside
functions are left out, because none of them adds to the package's API.

Positives with fixtures: a pointer to an unexported struct, an imported
interface, an imported mutex, a generic struct, and a struct in a grouped
declaration. Near misses with fixtures: an unexported struct, a named
field, an alias of a struct type, a struct declared inside a function, an
exported struct in package main, and one in a test file.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight modules of
applications A–D in the private application monorepo that the run covers reports
104 findings, 19 in the applications and 85 in golib, none in tests.
Most compose request and document types: 31 embed one extensibility
struct in a WSDL model, 12 embed shared object fields in an OpenRPC model,
and the passkey module embeds request types in its transport types. Two
embed `sync.Mutex`, which `embedded-mutex` also reports. All are real
embeddings in exported structs, correct by the contract; none is a
defect. One golib module did not load because of a type error in its own
tests, so its findings come from its non-test packages only.

## Presets

Embedding is the idiomatic way to compose behaviour, and many packages
embed on purpose, so the rule goes to the opt-in restriction preset for
libraries that want their exported structs' API spelled out.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to tell package-level declarations from
local ones, and visits type declarations. It skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Naming the field changes every promoted selector.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
