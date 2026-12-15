# Regexp Compile Constant Rule Admission, 2026-12-07

## Decision

Admit `regexp-compile-constant` to the opt-in `style` preset at warning
severity, without a fix. It ports gocritic's `regexpMust`.

## Defect And Sources

`regexp.Compile` and `regexp.CompilePOSIX` return an error when the
pattern does not parse. With a constant pattern, the result is fixed when
the code is written, so the error handling can never take a different
path at run time. `regexp.MustCompile` panics instead, and the regexp
package documentation recommends it for initializing global variables
that hold compiled patterns. gocritic v0.15.0 (`regexpMust`) matches
`regexp.Compile($pat)` and `regexp.CompilePOSIX($pat)` where `$pat` is a
constant.

## Contract

The rule visits calls on the types tier and reports a call of the package
function `regexp.Compile` or `regexp.CompilePOSIX` with one argument whose
value is a string constant, including a named constant or a constant
concatenation. The report covers the call. No fix is offered, because
`MustCompile` returns one value and panics where `Compile` returned an
error, so the caller's error handling has to change by hand.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers gocritic's
package-level and local cases, a parenthesized pattern, a named constant
and a constant concatenation. Near misses are `MustCompile`, non-constant
patterns, a function value holding `regexp.Compile`, and other regexp
functions.

## False-Positive Boundary

Every report is a constant pattern whose error result is fixed at build
time, so the rule reports nothing that is wrong.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. The rule reported nothing: constant patterns
in this code already use MustCompile.

## Preset

A style preference about error handling, so the opt-in `style` preset.

## Compatibility

A new rule in an opt-in preset. Default output does not change. It ships
in a minor release.

## Cost

Constant work per call.
