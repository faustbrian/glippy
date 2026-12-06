# Generic Receiver Name Rule Admission, 2026-12-06

## Convention

Go Code Review Comments asks for a receiver name that reflects its type,
often one or two letters such as `c` for `Client`, and not a generic name
such as `self` or `this` from object-oriented languages:

```go
func (self *Client) Close() error { return self.conn.Close() }
```

A receiver named `_` says nothing an omitted name would not. Staticcheck
reports both as ST1006 and enables it by default. This record is part of
DEVELOP-6525: the earlier parity work left ST1006 out of scope as noise,
which the preset policy does not allow, and mono lost the check when
mono#701 removed Staticcheck; before that, mono had it on.

## Existing Coverage

`inconsistent-receiver-name` (ST1016) reports a type whose methods use
different receiver names, not the choice of name itself.

## Contract

The rule reports a method declaration whose single receiver is named
`self` or `this`, with "receiver name should be a reflection of its
identity; don't use generic names such as "this" or "self"", or `_`, with
"receiver name should not be an underscore, omit the name if it is unused".
Other generic names such as `me` are not reported, as in Staticcheck.

## Near Misses

Staticcheck's `CheckReceiverNames` fixture is reproduced: short names,
an omitted name, and repeated names across methods. Added for this rule: a
plain function named `self` with a parameter named `this`, and a method of
a generic type with an ordinary receiver name.

## Parity With Staticcheck

On the fixture, Staticcheck v0.8.2 and the rule report the same two
receivers. Staticcheck iterates each type's method set and compares the
receiver type with the declared type, which skips every method of a
generic type; Glippy reads the declaration and reports those too. The
parity table records that difference as intended. Both skip generated
files.

## False-Positive Boundary

Every report is a receiver named `self`, `this` or `_`. None changes
behaviour, which is why the rule is opt-in.

## Preset

`restriction`. Code written by people coming from other languages uses
`self` widely and compiles and runs correctly, so the rule is a
convention, not a defect check.

## Tier, Generated Files, Versions, And Suppressions

Types tier on function declarations, so ill-typed packages are skipped
like the rest of the Staticcheck ports. It skips generated files,
supports Go 1.25 and later, and honours ordinary suppressions and
`//lint:ignore ST1006`.

## Fix

For `_`, the safe `omit-blank-receiver` fix deletes the name and the
space after it, as in `func (T) M()`. An unnamed receiver and a blank one
are the same to the compiler. A comment between the name and the type is
removed with it. No fix is offered for `self` or `this`, because choosing a
name is the author's call.

## Frequency And Dogfood

A read-only run over the ten mono applications at origin/main d9e60463 and
the 138 golib modules found no reports, so the rule is preventive there.
Three golib modules did not load in their local checkouts:
`go-identity/oauth`, `go-identity/reference` and `go-passkey`. Staticcheck
v0.8.2 with only this check reports the same counts in every mono
application. Each method declaration costs one name comparison.

## Compatibility

A new rule in the opt-in `restriction` preset. It changes no profile, so it
ships in a minor release.
