# Pointer Receiver On Reference Type Rule Admission, 2026-12-07

## Candidate

The [expert guidance survey](go-expert-guidance-2026-12-04.md) records "No
pointer receivers on map, function, or channel types" from Code Review
Comments ("Receiver Type") and the Google style guide, with no hits, and
called it preventive. It was never shortlisted. The audit of dropped work
(row B20, DEVELOP-6714) notes that zero hits are not a reason to drop a
rule. This record admits `pointer-receiver-on-reference-type` to the
restriction preset.

## Existing Coverage

None. `pointer-to-reference-type` reports parameters, not receivers, and
`mixed-receiver-type` reports a type mixing value and pointer receivers.

## Contract

The rule reports a method whose receiver is a pointer to a named type
whose underlying type is a map, function or channel, generic types
included, unless the body assigns through the receiver, as `*m = value`
does in an UnmarshalJSON that allocates the map or a Reset that clears it.
The finding underlines the receiver type and names the method, the type
and its kind.

Positives with fixtures: a map, a function, a channel and a generic map
type. Near misses with fixtures: a value receiver, an UnmarshalJSON that
assigns a new map, a Reset that assigns nil, a plain function, a struct
type and a slice type.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight modules of
applications A–D in the private application monorepo that the run covers reports
no findings, as the survey predicted. One golib module did not load
because of a type error in its own tests.

## Presets

The survey found no instance, and the guidance it cites is a convention:
the pointer receiver works, and a type may keep all its methods on pointer
receivers for consistency when one of them replaces the value. The rule
goes to the opt-in restriction preset.

## Tier, Generated Files, Versions, And Suppressions

The rule needs type information to read the receiver's underlying type,
and visits function declarations. It skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Every use of the receiver in the body changes with it.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
