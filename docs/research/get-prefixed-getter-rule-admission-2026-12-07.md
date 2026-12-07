# Get-Prefixed Getter Rule Admission, 2026-12-07

## Candidate

Row B28 of the DEVELOP-6707 audit, the `Get` prefix part. Effective Go says
a getter for a field `owner` is called `Owner`, not `GetOwner`, and the
Google style guide agrees. The [expert guidance
survey](go-expert-guidance-2026-12-04.md) found no production hits and did
not shortlist it; zero hits are not a reason to reject, so DEVELOP-6714
admits it as a restriction rule.

## Existing Coverage

`identifier-naming` checks MixedCaps and initialisms, not prefixes.
Nothing reports `Get` getters.

## Contract

The rule reports a method, with a receiver, whose name is `Get` followed
by an upper-case letter, that has no parameters and exactly one result.
Package-level functions, methods named `Get` alone, `Getaway`-style words,
methods with parameters, with no result or with two results, and
unexported methods are not reported. Generated files, such as protobuf
code with its `GetX` accessors, are excluded like every generated file.

Positives with fixtures: a value receiver getter and a pointer receiver
getter with a named result. Near misses with fixtures: `Get`, a getter
with a parameter, `Getaway`, two results, no result, an unexported
`getName`, a package-level `GetDefault` and `Get_Raw`.

## Fix

None. Renaming an exported method breaks its callers and any interface it
implements.

## Frequency And Classification

FREQ

## Presets

Restriction: interfaces declared by other projects and generated clients
often fix `Get` names.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on function declarations. It skips generated files, supports
Go 1.25 and later, and honours ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
