# Complexity Metrics Rules Admission, 2026-12-12

## Defects

A function with many independent paths needs many tests and is easy to
break when one path changes; one with deeply nested, interrupted control
flow is hard to follow. golangci-lint measures the first with gocyclo
and cyclop and the second with gocognit, three of the complexity checks
DEVELOP-6751 ports. maintidx, the fourth, is not ported here.

## Existing Coverage

No compiler, `go vet` or Staticcheck check measures complexity. Glippy's
complexity preset has `excessive-nesting`, `too-many-lines`,
`too-many-parameters` and `too-many-results`, which bound one structural
dimension each.

## Contracts

Both rules measure each function declaration and function literal on
its own, outside nested function literals, skip `_test.go` files unless
`include-tests` is set, and report at the function name or `func`
keyword when the value exceeds the `maximum` option, 30 by default as in
golangci-lint's defaults for gocyclo and gocognit.

`cyclomatic-complexity` counts one, plus one for each `if`, `for` and
`range` loop, each non-default `case` and `select` clause, and each `&&`
and `||`, as gocyclo does.

`cognitive-complexity` follows Sonar's definition as gocognit does: each
`if`, `else if`, `else`, `switch`, type switch, `select`, `for` and
`range` adds one, the nesting structures add one more per enclosing
level, each `goto` and labeled `break` or `continue` adds one, each run
of like boolean operators adds one, and a call of the function's own
name, or a method of that name, adds one for recursion.

Unlike gocyclo and gocognit, which count a closure in its enclosing
function, gocognit with an extra nesting level, both rules measure a
closure on its own, as `excessive-nesting` does. cyclop's package-average
limit is not ported.

## Near Misses

Fixtures pin exact values for functions that combine every counted
construct: `&&` and `||`, a three-clause loop, a range loop, a switch
with a multi-value case and a default, a select with a default, a type
switch, a select with a plain `break`, a block with `continue`, a
labeled `break`, `goto`, an else-if chain, a recursive call and a
recursive method call. A closure is measured on its own and not counted
in its enclosing function, the maximum is exclusive, and test files are
skipped by default.

## False-Positive Boundary

Both values are exact for their definitions. Whether a function above
the threshold should be split is a design judgement; long table-driven
dispatch functions score high and are often clearest as they are.

## Presets, Tier And Fix

Both rules join `complexity`, as the gap analysis proposed, which the
`strict` profile includes. They are syntax rules, read each function
once, skip generated files, support Go 1.25 and later, and honor ordinary
suppressions. No fix is offered.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules, at the default maximum of 30,
reports:

- `cyclomatic-complexity`: 2,276 functions, 99 in the private
  monorepo and 1,623 in go-identity, with a median of 39 and a maximum
  of 348 for go-identity's generated-style feature reference table.
- `cognitive-complexity`: 1,827 functions, 117 in the private monorepo
  and 1,029 in go-identity, with a median of 41 and a maximum of 442.

Outside go-identity the hits are long configuration loaders and
analyzers, such as go-analysis's configuration validation at 61.

## Compatibility

Both rules join `complexity`, which the `strict` profile enables, so
they add findings there; this is a minor change with release notes.
