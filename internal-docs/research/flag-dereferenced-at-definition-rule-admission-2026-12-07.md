# Flag Dereferenced At Definition Rule Admission, 2026-12-07

## Decision

Admit `flag-dereferenced-at-definition` to the `suspicious` preset at
warning severity, without a fix. It ports gocritic's `flagDeref`.

## Defect And Sources

`flag.Bool`, `flag.String` and the other value constructors register a
flag and return a pointer that `flag.Parse` fills in later. The flag
package documentation says the returned value is the address of a
variable that stores the flag's value. Dereferencing it in the defining
expression, as in `name := *flag.String("name", "x", "")`, reads the
variable before any command line has been parsed, so the program always
sees the default and the flag the user passes has no effect. gocritic
v0.15.0 (`flagDeref`) matches `*flag.Bool($*_)`, `Duration`, `Float64`,
`Int`, `Int64`, `String`, `Uint` and `Uint64` and reports that the
immediate dereference "is most likely an error".

## Contract

The rule visits star expressions on the types tier and reports a
dereference whose operand, ignoring parentheses, is a call of one of
those eight constructors, as a package function of `flag` or as a method
of `*flag.FlagSet`. The report covers the dereference. No fix is offered,
because the dereference has to move after `Parse`.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers gocritic's eight
constructors at package level and in a function, a parenthesized
`FlagSet` method, and a `FlagSet` method in an expression. Near misses are
gocritic's negative cases: a kept pointer dereferenced after `Parse`, the
`Var` forms, a dereference of another pointer or call, and
`*flag.Lookup(...)`.

## Divergence From gocritic

`*flag.FlagSet` methods are reported as well as the package functions;
the same dereference reads the default for a flag set.

## False-Positive Boundary

The dereference always runs when the flag is registered, so it reads the
default: a flag set parses its arguments only after its flags are
defined. A report is wrong only when the author wanted the default and
also registered a flag that can never change it, which is itself a
defect in the command-line interface. The rule therefore sits in
`suspicious`, where every report must be a real defect.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. The rule reported nothing, so no defect was
filed. It is preventive.

## Preset

Every report is a flag the user cannot set, so `suspicious`.

## Compatibility

A new rule in the `suspicious` preset, which the strict and pedantic
profiles enable. Default output does not change. It ships in a minor
release.

## Cost

Constant work per dereference.
