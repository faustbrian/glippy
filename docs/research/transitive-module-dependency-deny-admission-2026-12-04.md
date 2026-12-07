# Transitive Module Dependency Deny Admission, 2026-12-04

## Defect

`architecture/module-dependency-deny` reported only direct imports of a denied
module. A module that a project has decided against still reaches the build
through any dependency that imports it, and the rule said nothing. On
application A, `golang.org/x/sys/unix` reaches the build through
`go.opentelemetry.io/otel/sdk/resource`, which no application A file imports
directly. DEVELOP-6508 tracks it, with go.mod require and deny lists.

## Existing Coverage

The [module-dependency-deny admission](module-dependency-deny-rule-admission-2026-12-04.md)
left transitive dependencies out. Policy rules see dependencies through
export data, and export data lists only the packages a dependency's exported
API and inlinable bodies refer to. An import used only in the body of a
function that is not inlined is missing, so a transitive check built on
export data would report some paths and miss others.

## Design

Two designs were open: anchor module-level findings in go.mod, a new
non-Go diagnostic source with its own suppressions and baselines, or give
policy rules the complete import graph and report at the import that brings
the module in. The second covers transitive denial without a new source
kind, and the finding sits where a developer can act on it: the import that
pulls the module in.

The graph comes from a metadata load: `go list -deps` through go/packages
with names, file lists and imports only, no compiled file lists, syntax or
types. go list reads every import declaration, so body-only imports are
complete. The load is rooted at the directories of the analyzed packages
rather than the original patterns, because a `file=` pattern naming a test
file matches no package in a load without tests; a program the go command
builds from named files, such as one tagged `ignore`, keeps a `file=`
pattern, because its directory selects nothing. The analyzer also skips the
test files of an augmented test variant, whose test-only imports the graph
leaves out. A start package missing from the graph is an error, never an
empty chain. A new prerequisite analyzer, `importgraph`, carries the graph.
Glippy's package adapter recognizes it by its result type and supplies one
graph per run, loaded on first use, so a run whose entries are all direct
pays nothing. Under analysistest the analyzer walks type-checked imports,
which is complete there because analysistest type-checks dependencies from
source. The adapter rejects the graph for analyzers with facts, whose cached
results are keyed by imported fact identity, which does not cover it.

Editor results stay current: the editor's workspace cache reruns a package
when a source it loaded changes. The editor always loads with an overlay,
which makes go/packages type-check every dependency from source, so the
cached entry lists dependency files too, and a closed workspace dependency
that gains an import of a denied module reruns the importing package. A test
covers that path. The persistent analysis caches never hold ordinary policy
analyzer results; the fact-bearing analyzers they do hold cannot ask for the
graph.

## Contract

`[[lint.policy.denied-modules]]` takes `transitive`, default `false`. With
`transitive = true`, besides every direct import of the module, each import
of a package whose dependencies reach a package of the module is reported at
the import path:

```text
architecture/module-dependency-deny: github.com/faustbrian/go-telemetry/v4
brings in denied module golang.org/x/sys through
github.com/faustbrian/go-telemetry/v4 -> go.opentelemetry.io/otel/sdk/resource
-> golang.org/x/sys/unix: use the standard library
```

The chain is the shortest one, ties broken by import-path order. A direct
import of the module is reported once, as before, and an import reaching
several transitive denied modules is reported once for each, including an
import of a package in another denied module. Module
membership, major-version separation, and overlap validation are unchanged.

## Deliberate Boundaries

- **Opt-in per entry.** Existing configurations keep their v1.2.0 findings;
  transitive denial is a wider reporting boundary, so it needs a key.
- **Every import that reaches the module is reported.** A dependency imported
  from many files is reported in each, because each is a place the module
  enters. Fixing or replacing the dependency clears them all.
- **Test-only paths are out of reach.** The graph is loaded without test
  variants, matching every policy rule, which never analyzes test files.
- **No go.mod checks.** A `require` line for a denied module that no package
  imports does not enter the build; once code imports it, the rule reports
  the import. A must-require list has no Go source to anchor in.
  DEVELOP-6550 tracks go.mod-anchored findings.

## Near Misses

Each has a fixture or test: a dependency whose imports reach only a module
sharing a prefix, a dependency reaching the next major version of a denied
module, a dependency reaching a denied module whose entry is not transitive,
a direct import of the denied module, which is not reported twice, an import
reaching two transitive denied modules, a package of one denied module
importing another, a test-only import left out of the graph, a single
test-file input, a program tagged `ignore` given as a file, and the same configuration with `transitive = false` on a
body-only import.

## False-Positive Boundary

A report names a real import chain from the configured build into the
denied module, so it is a dependency on that module by construction. A chain
can run through a build-tag or platform-specific file of a dependency; the
graph follows the configured build tags, GOOS and GOARCH.

## Preset, Tier, And Exclusions

Unchanged from the module-dependency-deny admission: the opt-in `policy`
group, selectable only by exact ID, `warn` by default, types tier through
the policy analyzer adapter, generated files analyzed, test files never.

## Fix

No fix is offered. Removing a transitive dependency means replacing the
dependency that brings it in.

## Frequency, Cost, And Dogfood

A read-only run on the ten Go applications in the private monorepo and the 92
golib modules denied `github.com/pkg/errors`, `github.com/golang/protobuf`,
`gopkg.in/yaml.v2`, `github.com/sirupsen/logrus` and `golang.org/x/exp`, all
transitively. It reported 4 findings, all logrus through testcontainers: two in
go-postgres's `postgrestest` package and two in application B's
`<app>-schema-manifest` command, which imports `postgrestest` in a production
binary. These measure adoption cost; nothing is configured in the monorepo by
this change. A probe denying `golang.org/x/sys` transitively on application A
reported the otel resource chain from the ticket, which export data could not
see. go-passkey's tests do not compile under the committed workspace
(DEVELOP-6505), and go-scim did not load offline in the local checkout.

The graph load added about half a second to a warm `glippy lint ./...` on
application C, from about 1.3 to about 2 seconds. Each imported package costs
one breadth-first search per transitive entry, remembered for the rest of the
run.

## Compatibility

This adds an optional key, default off, to an opt-in policy rule. Entries
without `transitive` report exactly what they did before, so it is a minor
change.
