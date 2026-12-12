# Complexity Metrics Rules Admission, 2026-12-12

## Defects

A function with many independent paths needs many tests and is easy to
break when one path changes; one with deeply nested, interrupted control
flow is hard to follow. golangci-lint measures the first with gocyclo
and cyclop and the second with gocognit, three of the complexity checks
DEVELOP-6751 ports.

The [complexity preset admission](complexity-preset-admission-2026-08-14.md)
deferred a cognitive score until a model had a defensible observable
contract beyond a weighted syntax score. Sonar's published cognitive
complexity specification, which gocognit implements and golangci-lint
ships, now supplies that contract: each increment is defined, so a
reported value can be checked by hand, and users migrating from
golangci-lint get the same threshold semantics. maintidx is declined for
the reason that admission gave: the maintainability index is a weighted
blend of Halstead volume, cyclomatic complexity and line count with no
observable meaning of its own.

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
of like boolean operators adds one, and a recursive call adds one,
recognized as gocognit does: a function's call of its own bare name, or
a method's call of its own name on one of its receiver names.

Unlike gocyclo and gocognit, which count a closure in its enclosing
function, gocognit with an extra nesting level, both rules measure a
closure on its own, as `excessive-nesting` does. cyclop's package-average
limit is not ported, and the rule follows gocyclo rather than cyclop,
which counts `default` clauses and defaults to a maximum of 10.

## Near Misses

Fixtures pin exact values for functions that combine every counted
construct: `&&` and `||`, a three-clause loop, a range loop, a switch
with a multi-value case and a default, a select with a default, a type
switch, a select with a plain `break`, a block with `continue`, a
labeled `break`, `goto`, an else-if chain, a recursive call, a recursive
method call and recursive calls through one and two type arguments.
Calls that only share the name, such as `json.Marshal` in `Marshal`,
`w.f.Close` in a method `Close` and a bare `Run` in a method `Run`, do
not count as recursion, and a bodyless declaration is skipped. A closure is measured on its own and not counted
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
- `cognitive-complexity`: 1,816 functions, 115 in the private monorepo
  and 1,024 in go-identity, with a median of 41 and a maximum of 442.

Outside go-identity the hits are long configuration loaders and
analyzers, such as go-analysis's configuration validation at 61.

## Compatibility

Both rules join `complexity`, which the `strict` profile enables, so
they add findings there; this is a minor change with release notes.
