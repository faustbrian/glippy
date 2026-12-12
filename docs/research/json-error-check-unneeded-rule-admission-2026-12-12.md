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
`json.MarshalIndent` call whose error result is assigned to a named
variable, in an assignment or a `var` declaration, while the argument's
static type is error-free. Error-free types are booleans, integers,
strings other than `json.Number`, byte slices, and arrays, slices,
pointers, structs and maps with string or integer keys built only from
error-free types, with no `MarshalJSON` or `MarshalText` method that
applies, as `unsupported-marshal` decides it with addressability, and no
recursion. Struct fields are the ones encoding/json encodes, found by
the same walk `unsupported-marshal` uses, now shared.

Differences from errchkjson: a recursive type is not error-free, since
encoding/json rejects cyclic values; fields promoted from unexported
embedded structs are followed, since encoding/json encodes them; a
pointer-receiver marshal method applies only to addressable values;
`Encoder.Encode` is not checked, since it can fail when writing; and a
`json.Number` map key counts as error-free, since keys are not
validated.

## Near Misses

Fixtures cover an error discarded into `_`, floats, interfaces, type
parameters, a recursive pointer struct and a recursive slice type, an
unexported embedded struct with a float field, `time.Time`, a
pointer-receiver `MarshalJSON` reached through a pointer, a
`MarshalText` value and map key, `json.Number`, channels, a same-named
function in another package, `Encoder.Encode`, a returned call and a
two-value type assertion. Positive fixtures cover a struct with every
error-free field kind and an excluded float, a pointer argument in a
`var` declaration, an integer-keyed map, and a pointer-receiver
`MarshalJSON` that a non-addressable value does not reach.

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
