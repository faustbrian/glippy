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
by an upper-case letter, that has no parameters and exactly one result,
unless an interface requires the name: a package-level interface of the
package or of a package it imports directly that declares a method of
that name and that the receiver type, or a pointer to it, implements.
Package-level functions, methods named `Get` alone, `Getaway`-style words,
methods with parameters, with no result or with two results, and
unexported methods are not reported. Generated files, such as protobuf
code with its `GetX` accessors, are excluded like every generated file.

Positives with fixtures: a value receiver getter, a pointer receiver
getter with a named result, and a getter of a type whose other getter an
interface requires. Near misses with fixtures: `Get`, a getter
with a parameter, `Getaway`, two results, no result, an unexported
`getName`, a package-level `GetDefault`, `Get_Raw`, and getters required
by a local interface and by an interface of an imported package.

## Fix

None. Renaming an exported method breaks its callers and any interface it
implements.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight
application modules of the external application codebase that the run
covers, one module at a time, first reported 6 findings, all in golib
test files and all on test doubles whose names an interface requires,
such as a fake AMQP channel's `GetNextPublishSeqNo` and a barcode library
binarizer's `GetWidth`. Those report names the author cannot choose, so
the rule now skips a method whose name an implemented interface requires.
The full rerun reports none; production code has no `Get` getters, as the
survey found. One golib module did not load because of a type error in
its own tests.

## Presets

Restriction: interfaces declared by other projects and generated clients
often fix `Get` names.

## Tier, Generated Files, Versions, And Suppressions

Types tier on function declarations, to see which interfaces a receiver
implements. It skips generated files, supports
Go 1.25 and later, and honours ordinary suppressions.

## Compatibility

A new opt-in restriction rule, so a minor change.
