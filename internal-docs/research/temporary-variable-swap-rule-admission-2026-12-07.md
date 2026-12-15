# Temporary Variable Swap Rule Admission, 2026-12-07

## Decision

Admit `temporary-variable-swap` to the opt-in `style` preset at warning
severity, with a safe fix. It ports gocritic's `valSwap`, one of the
default checks that DEVELOP-6746 brings into Glippy.

## Defect And Sources

Go evaluates every operand of a tuple assignment before it assigns any of
them, so `x, y = y, x` swaps two values. gocritic v0.15.0
(`checkers/rules/rules.go`, `valSwap`) matches the statement sequence
`$tmp := $y; $y = $x; $x = $tmp` and reports "can re-write as
`$y, $x = $x, $y`". It offers no fix.

## Contract

The rule visits block statements and the bodies of case and select
clauses on the types tier. It reports three adjacent statements where the
first declares a new variable with `:=` from an operand, the second
assigns the other operand to the first, and the third assigns that
variable back to the other operand. Both operands must be the same
storage location written the same way on both sides: an identifier for
the same object, a field selector, a dereference, or an index expression
whose index is the same constant or variable. The two operands must
differ, and the second operand must not mention the first: in
`tmp := n; n = n.next; n.next = tmp` or `tmp := i; i = a[i]; a[i] = tmp`
the sequential form writes the second location through the new value of
the first, while a tuple assignment evaluates both locations before it
assigns either, so the two are not equivalent and the sequence is not
reported. The report covers the three statements. The safe fix
`use-tuple-assignment` replaces them with a tuple assignment. It is
offered only when neither operand's address is computed through a
pointer: no dereference, no field or index reached through a pointer, and
no index into a slice that is not held in a variable. Through a pointer,
aliasing can move one location when the other is written, as in
`tmp := a.next; a.next = b.next.v; b.next.v = tmp` with `a == b`, and the
tuple assignment would then write a different location. The fix also
needs the temporary to be unused elsewhere and no comment inside the
statements.

## Fixture

`internal/rulecatalog/gocritic_style_b_test.go` covers gocritic's field,
variable and pointer swaps, an index swap, swaps inside a switch case and
a select case, and checks the fixed source for variables, slice elements held in a
variable, value struct fields and map entries. Swaps through a pointer,
gocritic's own field swap through `*pair` and its pointer swaps among
them, an aliasing chain through `b.next.v`, an element of a slice of
slices and an index through `*[2]int`, are reported without a fix. A
temporary read again after
the swap is reported without a fix, and a comment inside the statements
withholds it. Near misses are gocritic's tuple swaps and its broken
`tmp := x; y = x; y = tmp`, a linked-list step through `n.next`, an
index by the first operand, a third statement that assigns another value,
operands with calls in their index, and the same operand on both sides.

## False-Positive Boundary

Every report is a swap that a tuple assignment states directly, so the
rule reports nothing that is wrong. Operands that contain calls are not
reported, because their evaluation order and count would change; that is
narrower than gocritic, which matches on syntax alone.

## Hit Run

A read-only, capped run on 2026-12-07 over the 12 Go modules of the
external application codebase and 253 local golib module directories,
including nested modules, ran the six rules ported for DEVELOP-6746
together. Seven golib module directories had packages that failed to
load from their local checkouts, all go-identity submodules and
go-passkey whose tests no longer match a changed dependency; their other
packages were analysed. A probe module confirmed that each rule reports
through the command line. The rule reported nothing.

## Preset

A readability rewrite, so the opt-in `style` preset, enabled by the strict
and pedantic profiles.

## Compatibility

A new rule in an opt-in preset. Default output does not change. It ships
in a minor release.

## Cost

Constant work per statement in a list. Building the fix scans the
package's uses once per report.
