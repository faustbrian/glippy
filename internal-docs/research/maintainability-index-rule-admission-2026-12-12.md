# Maintainability Index Rule Admission, 2026-12-12

## Defect

A long function dense with operators, operands and branches is costly
to read and change. golangci-lint's maintidx scores this with the
maintainability index, one of the complexity checks DEVELOP-6751 ports.
The [complexity metrics record](complexity-metrics-rules-admission-2026-12-12.md)
queued it as its own change.

## Existing Coverage

`cyclomatic-complexity`, `cognitive-complexity` and `too-many-lines`
bound one input each; none combines them.

## Contract

`maintainability-index` computes, for each function declaration, the
truncated `max(0, (171 - 5.2 ln(V) - 0.23 C - 16.2 ln(L)) * 100 / 171)`,
where V is the Halstead volume, C the cyclomatic complexity and L the
lines from the `func` keyword to the closing brace, and reports the
function when the index is below `minimum`, 20 by default. It counts
operators and operands exactly as yagipy/maintidx v1.0.0 does, the
version golangci-lint ships, including its quirks: an index expression
counts as braces, and an identifier the parser does not resolve within
the file, such as a package name, a selected field, a builtin or a
declaration in another file, counts as an operator. To reproduce that,
the rule parses the file a second time with object resolution. Like
maintidx it measures closures with their declaration. The message gives
the index, the Halstead volume and the cyclomatic complexity, as
maintidx does.

Differences from maintidx: test files are skipped unless `include-tests`
is set, as for the other complexity rules; the finding is on the
function name rather than the `func` keyword; in a cgo file the original
source is measured rather than the generated code, so a function that
calls C scores differently; and a function whose `//line` directives put
its end before its start, where maintidx's logarithm is undefined, is
skipped.

## Near Misses

The fixture's six functions cover the counted constructs: receivers,
variadic parameters and spread calls, grouped constants, `for` and
`range` loops with and without keys, `if`/`else`, expression `switch`
with a default, `select` with a send, `go`, `defer`, closures, type
assertions, slices, index expressions, composite literals, channel types
with and without an arrow, an interface method, a type switch and a
generic instantiation. The expected index, volume and complexity of each
are the values the maintidx command prints for the same source, and the
minimum's boundary is pinned on both sides. On go-cli the rule and
maintidx report the same function with the same values.

## False-Positive And False-Negative Boundaries

The index is exact for its definition; whether a low-scoring function
should be split is a design judgement. Because the quirks are kept, the
score of the same code can change when a used declaration moves to
another file.

## Preset, Tier And Fix

The rule joins `complexity`, which only the `strict` and `pedantic`
profiles include. It is syntax-only, skips generated files, supports Go
1.25 and later, honors ordinary suppressions, and offers no fix. The
second parse runs only when the rule is enabled.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 546 functions, 30 in the
private monorepo and 408 in go-identity, with a median index of 14, such
as go-analysis's driver at 9. The rule adds findings to the `strict`
profile, a minor change with release notes.
