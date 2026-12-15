# JSON Error Check Unneeded Rule Admission, 2026-12-12

## Defect

`json.Marshal` fails only for values it cannot encode. When the
argument's type can never produce such a value, the returned error is
always nil and the branch that handles it is dead code that suggests a
failure mode that does not exist. golangci-lint's errchkjson reports
this with `check-error-free-encoding`, the part of errchkjson that
DEVELOP-6751 still had to port.

## Existing Coverage

`unsupported-marshal` reports types that always fail to encode, and
`marshal-without-exported-fields` covers errchkjson's
`report-no-exported`. errchkjson's default mode, which reports errors
discarded into `_`, is covered by `blank-error-discard` and the
discarded-error rule for bare calls. Nothing reported a needless check.

## Contract

`json-error-check-unneeded` reports a `json.Marshal` or
`json.MarshalIndent` call whose error result is assigned to anything but
`_`, in an assignment or a `var` declaration, while the argument's
static type is error-free. Error-free types are booleans, integers,
strings other than `json.Number`, byte slices, and arrays, slices,
pointers, structs and maps with string or integer keys built only from
error-free types, with no `MarshalJSON`, `MarshalText`, `MarshalJSONTo`
or `AppendText` method that applies, as `unsupported-marshal` decides it
with addressability, and no recursion. The last two are the methods
encoding/json calls when built on encoding/json/v2, which Go 1.27 does
by default; for the same reason a candidate field, exported or an
embedded struct and not tagged `-`, including one a dominant field
hides, whose tag has an option other than `omitempty`, `string` and
`omitzero`, such as v2's `format` or `embed`, or a non-empty name the
legacy encoder rejects, makes the struct count as able to fail, because
the v2-based build reads every candidate's tag. Struct fields are the
ones encoding/json encodes, found by the same walk `unsupported-marshal`
uses, now shared.

Differences from errchkjson: a recursive type is not error-free, since
encoding/json rejects cyclic values; fields promoted from unexported
embedded structs are followed, since encoding/json encodes them; a
pointer-receiver marshal method applies only to addressable values; and
map keys of `json.Number` or of a string kind with a `MarshalText`
method conservatively count as able to fail, although the v2-based
build's legacy mode does not call those methods on keys.

## Near Misses

Fixtures cover an error discarded into `_`, floats, interfaces, type
parameters, a recursive pointer struct and a recursive slice type, an
unexported embedded struct with a float field, `time.Time`, a
pointer-receiver `MarshalJSON` reached through a pointer, a
`MarshalText` value and integer map key, `AppendText` and
`MarshalJSONTo` methods, a byte slice whose element pointer has
`MarshalJSON`, float map keys, a float map value, a recursive generic
type, a v2 `format:` tag option, also on a field a dominant field hides,
an invalid tag name, `json.Number` as a value and a map key, channels, a
same-named function in another package, `Encoder.Encode`, a returned
call and a two-value type assertion. Positive fixtures cover a struct
with every error-free field kind and an excluded float, a pointer
argument in a `var` declaration, an integer-keyed map, a struct
promoting fields through an embedded pointer, `nil`, a struct embedding
itself through a pointer, and a pointer-receiver `MarshalJSON` that a
non-addressable struct or array does not reach.

## False-Positive And False-Negative Boundaries

A reported call cannot fail with the argument's current type. Removing
the check is still a choice: a field that can fail added later would
turn the dropped error into a silent bug, which is why the rule is
opt-in. Errors that are returned, passed to a function or compared
inline are not reported.

## Preset, Tier And Fix

The rule joins `restriction`, rather than `pedantic` as the gap analysis
proposed, because keeping a defensive check is a reasonable policy. It
needs types, skips generated files and packages with type errors,
supports Go 1.25 and later, honors ordinary suppressions, and offers no
fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 517 calls, 114 in the private
monorepo and 174 in test files, most often for `map[string]string`,
`[]string` and plain structs such as go-webauthn's `Credential`.

## Compatibility

The rule is in `restriction`, which only exact rule selection enables,
so this is a minor change.