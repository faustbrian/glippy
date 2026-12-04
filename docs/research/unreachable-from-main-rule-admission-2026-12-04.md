# Unreachable From Main Rule Admission, 2026-12-04

## Defect

In an application module, code under an `internal` directory can only be
imported by that module. An exported function or method there that no main
package can reach is dead:

```go
// internal/store/store.go
func Load() {}
func LegacyLoad() {} // no main package calls it
```

Because `LegacyLoad` is exported, `unused-identifier` and Staticcheck U1000
treat it as API and never report it. This is item 2 of DEVELOP-6496.

## Existing Coverage

No Glippy rule asks whether code is reachable from `main`. `unused-identifier`
and U1000 judge one package and count every exported identifier as used.
`golang.org/x/tools/cmd/deadcode` performs the analysis, but outside the linter
and without suppressions, configuration, or editor and CI reporting. This rule
uses the same analysis, `golang.org/x/tools/go/callgraph/rta`.

## Contract

When the load contains at least one main package, the rule builds SSA for the
whole program, standard library included, and runs rapid type analysis from
the `init` and `main` functions of every main package. It reports each
exported function and exported method declared in a non-test file of a
package whose import path has an `internal` element, when RTA never reaches
it. Reachability is compared by source position, so test variants of a
package share one answer.

Options:

- `include-tests` (default false) also roots the analysis at every
  `Test`, `Benchmark`, `Fuzz`, and `Example` function and test package
  initializer, as `deadcode -test` does.
- `roots` lists extra entry points reached by reflection, plugins, or
  generated registries, written as `import/path.Function` or
  `import/path.Type.Method`.

Like `deadcode`, an empty method whose name matches a method of an interface
in its package is a marker method and is not reported, and RTA treats the
methods of types converted to interfaces as reachable when a matching dynamic
call or reflection could reach them.

## Engine Change

A package rule that declares dependency syntax now also receives
`ProgramPackages`, read-only views of every package in the load and its
dependencies, and `ProgramValue`, a memo shared by that rule's callbacks in
one run. The rule builds the program and runs RTA once per load and reuses
the result for every internal package. Findings still target only the
callback's own files, and the native cache key already covers the whole load.

## Near Misses

These do not report, and each has a fixture: functions reached from `main`,
methods called through an interface value, methods of types converted to an
interface, marker methods, unexported functions, test files, packages outside
`internal`, configured roots, functions reached from tests with
`include-tests`, a module with no main package, and a program with type
errors.

## False-Positive Boundary

A report means RTA finds no path from any main package in the load. It can be
wrong when an entry point is reached only through `go:linkname`, assembly, or
reflection RTA cannot model, which the `roots` option covers, when the code is
used only under other build tags or platforms, or when the load leaves out
some main packages. The rule is meant for whole-module runs such as
`glippy check ./...`; an editor session that loads one package without its
main packages reports nothing.

## Preset

The ticket asks for an opt-in restriction rule. It needs whole-program
loading and only makes sense for application modules, so it joins the
`restriction` preset, which is enabled rule by rule.

## Tier, Generated Files, Versions, And Suppressions

It is a package rule at the types tier with dependency syntax. Generated
files are not report targets. A type error anywhere in the program disables
the rule for that load rather than risk reporting live code. It supports Go
1.25 and later and honors ordinary suppressions.

## Fix

No fix is offered. Removing an unreachable function may leave other code
unused, and whether to delete or wire it up is a program decision.

## Frequency, Cost, And Dogfood

PARITY_RESULTS

Loading the whole program from source and building SSA dominates the cost:
about eight seconds for the location application against about one second
for the types tier alone. The rule runs only when selected by ID, so the
default and curated profiles pay nothing.

## Compatibility

This is a new opt-in rule in the restriction preset and changes no existing
rule. The `ProgramPackages` and `ProgramValue` accessors are additive.
