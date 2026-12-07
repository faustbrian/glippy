# Append Result To Other Slice Rule Admission, 2026-12-07

## Decision

Admit `append-result-to-other-slice` to the opt-in `restriction` preset as a
types-tier rule. It ports gocritic's `appendAssign` check and reports
`x = append(y, ...)` or `x := append(y, ...)` where `y` is a different slice
variable, field or index expression than `x`. No fix is offered.

## Defect

`p.positives = append(p.negatives, v)` is a typo for appending to
`p.positives`: it drops what `p.positives` held and can write into
`p.negatives`' backing array.

## Source

gocritic v0.15.0, `checkers/appendAssign_checker.go`. The rule keeps its
exclusions: a blank target, an append whose spread arguments include the
target (the prepend idiom), a base that is a slice of an array, a base that
is a literal or a call, and an index target assigned from a plain variable,
as in `m[k] = append(xs, v)` after `xs := m[k]`.

## Fixture

`internal/rulecatalog/gocritic_defects_b_test.go` follows gocritic's
`appendAssign` testdata: positives for a variable, a field, a map element, a
declaration and a resliced base; near misses for the same slice, a reslice
of it, a blank target, the prepend idiom, a literal, an array slice, a map
element read first, a call base, tuple assignments and an op-assign.

## Hit Run

One capped, sequential run over the applications of the private application
monorepo and 253 golib module directories found 44 reports, 20 in tests. All
build a new slice from another on purpose, such as joining two lists of
validation errors or extending a fixed argument list. None is a defect. Seven golib module directories failed to load from
their local checkouts.

## Preset

`restriction`: building a new slice from another is common and correct, so
the rule is opt-in. The aliasing hazard it can point at is reported precisely
by `shared-append-base` in the suspicious preset.
