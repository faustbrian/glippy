# Unreachable From Main Rule Admission, 2026-12-04

## Defect

In an application module, code under an `internal` directory can only be
imported from below its parent directory, which in practice means the module
and any module nested below it. An exported function or method there that no main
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

Only modules that contain a main package are judged, so a library module in
the same workspace load is never reported. Within such a module, the exported
functions and methods of exported types in public, non-main packages are also
roots, because other modules may call them; `deadcode` does not root them and
reports internal code that only that API uses. The public API of a module
nested below a main module's path, such as an adapter module in a workspace,
is rooted the same way, because Go lets it import the parent's internal
packages; a nested module the load leaves out cannot be seen. The roots include methods
promoted into exported types and type aliases from embedded internal types,
and, because a generic function has no callable instance of its own, the
concrete functions a generic API function or method calls or references. A
configured root in a loaded package that matches no function is reported on
that package instead of being ignored, without aborting the run, and the
`(*Type).Method` spelling the rule prints is accepted. As in `deadcode`,
RTA treats the methods of types converted to interfaces as reachable when a
matching dynamic call or reflection could reach them.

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
interface, called generic functions, unexported functions, generated files,
packages outside `internal`, internal code used by the module's public API,
including generic API functions and methods promoted through embedding and
aliases,
configured roots in both spellings, functions reached from tests with
`include-tests`, a module with no main package, a library module beside an
application in one workspace, and a program with type errors. A type error
in a test file does not disable the rule when `include-tests` is off.

## False-Positive Boundary

A report means RTA finds no path from any main package in the load. It can be
wrong when an entry point is reached only through `go:linkname`, assembly, or
reflection RTA cannot model, which the `roots` option covers, when the code is
used only under other build tags or platforms, or when the load leaves out
some main packages. Two known gaps remain: methods promoted into a generic
exported type from an embedded internal type are not entry points, and a
configured root declared only in a test file is reported as unmatched while
`include-tests` is off. The rule is meant for whole-module runs such as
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

Parity was measured against `golang.org/x/tools/cmd/deadcode` at the same
`x/tools` version, filtering its output to exported functions and methods in
non-test files of internal packages, on the ten applications under the
monorepo's `apps` directory and all 139 `golib` modules.

On the applications the two tools report exactly the same 453 positions:

| Application | Hits |
| --- | ---: |
| `document` | 25 |
| `forex` | 3 |
| `location` | 24 |
| `postal` | 180 |
| `rate` | 68 |
| `ship` | 24 |
| `track` | 129 |
| `checkout`, `identity`, `mcp` | 0 |

On `golib`, ten modules have a main package. The rule reports 25 positions,
all of which `deadcode` also reports: `glippy` 16, `go-queue` 4,
`go-library-tools` 3, `go-international` 1, and `go-openrpc` 1. `deadcode`
reports 29 more in `go-openapi`, `go-international`, `go-wire`,
`go-authorization`, `go-postgres`, and `go-lease`; each is internal code
that the module's public API calls, which this rule roots and `deadcode`
does not. The rule never reports a position `deadcode` does not.

The sampled hits are dead code rather than confirmed defects. The location
application's original legacy-import `Coordinator`, for example, has been
replaced by the online coordinator that `location-online-migrate` runs. One
cluster is recorded as a suspicion on the location defect parent,
DEVELOP-4875: the location candidate cache and its carrier policies are
reached only from a probe script, so either the cache was never wired into
the service or it is dead. No code was removed.

Loading the whole program from source and building SSA dominates the cost:
about eight seconds for the location application against about one second
for the types tier alone. The rule runs only when selected by ID, so the
default and curated profiles pay nothing. `glippy lint --fix` revalidates
each fixed file with the full selection, so selecting this rule beside fixing
rules repeats that cost per fixed file; run it in a separate check.

## Compatibility

This is a new opt-in rule in the restriction preset and changes no existing
rule. The `ProgramPackages` and `ProgramValue` accessors are additive.
