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
golangci-lint get the same threshold semantics. maintidx, a fixed
formula over Halstead volume, cyclomatic complexity and line count,
follows in its own change in the same opt-in preset.

## Existing Coverage

No compiler, `go vet` or Staticcheck check measures complexity; the
complexity preset's other rules bound nesting, lines, parameters and
results.

## Contracts

Both rules measure each function declaration and literal on its own,
skip `_test.go` files unless `include-tests` is set, and report when the
value exceeds `maximum`, 30 by default as in golangci-lint.
`cyclomatic-complexity` counts one plus each `if`, `for`, `range`,
non-default `case` and `select` clause, `&&` and `||`, as gocyclo does.
`cognitive-complexity` follows Sonar's definition as gocognit does:
each `if`, `else if`, `else`, `switch`, type switch, `select`, `for` and
`range` adds one, nesting structures one more per enclosing level, each
`goto` and labeled `break` or `continue` one, each run of like boolean
operators one, and recursion one per function however many self-calls
it makes, recognized as gocognit does: a function calling its own bare
name, or a method its own name on one of its receiver names. Indirect or
mutual recursion is not recognized.

Unlike gocyclo and gocognit, which count a closure in its enclosing
function, both rules measure it on its own. cyclop's package average is
not ported, and unlike cyclop the rule does not count `default` clauses.

## Near Misses

Fixtures pin exact values for functions that combine every counted
construct, two self-calls through type arguments counted once, and calls that only share
the function's name, such as `json.Marshal` in `Marshal` and `w.f.Close`
in `Close`, which do not count. Closures are measured alone, bodyless
declarations and test files skipped.

## Boundaries, Presets, Tier And Fix

Both values are exact for their definitions; whether a function above
the threshold should be split is a design judgement. Both rules join
`complexity`, as the gap analysis proposed, which the `strict` profile
includes. They are syntax rules, skip generated files, support Go 1.25
and later, honor ordinary suppressions, and offer no fix.

## Frequency, Cost, And Dogfood

At the default maximum of 30, a read-only run over 248 Golib modules,
seven of which did not load, and nine private application modules
reports 2,276 functions for `cyclomatic-complexity` (99 private, 1,623
in go-identity, median 39, maximum 348) and 1,813 for
`cognitive-complexity` (115 private, 1,024 in go-identity, median 41,
maximum 442). The rest are long configuration loaders and analyzers,
such as go-analysis's configuration validation at 61. The rules add
findings to the `strict` profile, a minor change with release notes.
