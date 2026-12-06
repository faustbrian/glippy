# Modulo By One Rule Admission, 2026-12-06

## Decision

Admit `modulo-by-one` to the opt-in `suspicious` preset at warning
severity. It ports Staticcheck's SA4028 in full. Before this,
`tautological-comparison` reported `x % 1` only inside a comparison with a
constant, and the parity table listed SA4028 as partial.

## Defect And Sources

Every integer divided by one leaves a remainder of zero, so `x % 1` is
always zero. Staticcheck v0.8.2 (`staticcheck/sa4028`) reports a binary
`%` whose right operand is an integer literal with the value one, written
as a literal with an optional sign, with the message "x % 1 is always
zero". Its documentation notes that named constants are not matched, since
their value may differ between builds.

## Contract

The rule visits binary expressions and assignments on the types tier. It
reports `x % y` and `x %= y` where `y` is an integer literal, optionally
parenthesized or with a unary plus or minus, whose constant value is one.
The report covers the whole expression or assignment, with Staticcheck's
message. `x %= 1` is reported too; Staticcheck does not match assignments,
but the result is the same constant zero.

`tautological-comparison` no longer reports a comparison whose operand is
such a remainder, so `x % 1 == 0` gets one finding, from this rule. It
still reports a remainder by a named constant equal to one.

## Fixture

`internal/rulecatalog/staticcheck_sa1027_sa4028_s1010_test.go` reports
Staticcheck's fixture shapes (`a % 1` on `int` and `uint`), `a % (1)`,
`a % -(-1)`, `c %= 1` and the remainder inside `a%1 == 0` with
`tautological-comparison` also enabled. Near misses are `a % 2`, a named
constant, `a % -1`, `1 % a`, `a % ^-2` (value one but not a literal),
`a % 1.0`, `c %= 2` and `c += 1`. The tautological-comparison fixtures now
use a named constant for the positive and `value%1 == 0` as a near miss.

## False-Positive Boundary

Every report is an expression whose value is zero regardless of its
operand. That is almost always a typo for another divisor, but a deliberate
`% 1` cannot be ruled out, such as a placeholder left in generated or
table-driven code, so the rule goes to `suspicious` like
`tautological-comparison` rather than `correctness`.

## Hit Run

A read-only run over the Go modules under `~/Developer/mono/apps` and the
local `~/Developer/golib` `go-*` modules on 2026-12-06 reported nothing. It covered the 10 Go modules under
`~/Developer/mono/apps` at `ae64a43e27` and 253 local `~/Developer/golib`
module directories, including nested modules. Eight golib module
directories had packages that failed to load from their local checkouts,
such as go-passkey and some go-identity submodules on stale branches;
their other packages were analysed. The rule is preventive.

## Preset

`suspicious`, matching `tautological-comparison`, which reported the same
shape inside comparisons before.

## Compatibility

A new rule in the opt-in `suspicious` preset, which the strict and pedantic
profiles enable. For a comparison of a literal `% 1` with a constant, the
finding moves from `tautological-comparison` to this rule. It ships in a
minor release.

## Cost

Constant work per binary expression and assignment.
