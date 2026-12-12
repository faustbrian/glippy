# Interface Method Count Rule Admission, 2026-12-12

## Defect

An interface that declares many methods is hard to implement and to
fake in tests, and usually serves several consumers that each need only
a few of its methods. golangci-lint's interfacebloat reports interfaces
with more than ten entries, one of the complexity checks DEVELOP-6751
ports.

## Existing Coverage

`api/interface-placement` owns where configured interfaces are declared
and notes that the method-count threshold belongs to interfacebloat. No
rule counted methods.

## Contract

`interface-method-count` reports an interface type, declared or
anonymous, that declares more methods than `maximum`, 10 by default as
in interfacebloat, on its `interface` keyword. It skips `_test.go` files
unless `include-tests` is set, like the other complexity rules.

Differences from interfacebloat: interfacebloat counts every element of
the body, so embedded interfaces and type-set terms count as methods;
the rule counts only declared methods, the elements with a name, so a
function-type term in a constraint is not counted either, since
composing small interfaces is the remedy it asks for.

## Near Misses

Fixtures cover an interface with embedded interfaces whose declared
methods are within the limit, constraints with a type-set term and with
a function-type term, the
maximum's boundary on both sides, and test files with and without
`include-tests`. Positive fixtures cover a named interface and an
anonymous one in a parameter.

## False-Positive And False-Negative Boundaries

The count is exact; whether a large interface should be split is a
design judgement, for example for a driver interface that mirrors a
protocol. An interface made large by embedding is not reported.

## Preset, Tier And Fix

The rule joins `complexity`, which only the `strict` and `pedantic`
profiles include. It is syntax-only, skips generated files, supports Go
1.25 and later, honors ordinary suppressions, and offers no fix.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules, seven of which did not load, and
nine private application modules reports 6 interfaces, one in the
private monorepo, with a median of 11 methods, such as go-feature-flags'
provider interface with 23. The rule adds findings to the `strict`
profile, a minor change with release notes.
