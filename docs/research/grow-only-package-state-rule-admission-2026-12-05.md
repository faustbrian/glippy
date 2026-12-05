# Grow-Only Package State Rule Admission, 2026-12-05

## Problem

A package-level map, slice or `sync.Map` that code adds to while the program
runs, and that nothing ever deletes from, clears or replaces, grows for the
life of the process. Keyed by request, user or message, it is a memory leak
that passes every test and runs the process out of memory under real
traffic. This is the grow-only-state candidate of DEVELOP-6601 under
DEVELOP-6600.

## Existing Coverage

`safety/no-mutable-global` reports composite package variables in general,
whether or not they grow. No rule looks at growth.

## Contract

The rule `grow-only-package-state` reports an unexported package variable
whose type is a map, a slice, `sync.Map` or `*sync.Map` when, across the
package's non-test files:

- a function other than `init` grows it: `m[key] = value`, an assignment
  operator or `++` on a map element, `v = append(v, ...)`, or `sync.Map`
  `Store`, `LoadOrStore` or `Swap`;
- nothing shrinks it: `delete`, `clear`, any other assignment to the
  variable, such as `v = nil` or `v = v[1:]`, or `sync.Map` `Delete`,
  `LoadAndDelete`, `CompareAndDelete` or `Clear`;
- it never escapes direct use: it is not passed to a function, assigned to
  another variable, returned, stored in a composite literal, addressed or used
  as a method value.

## Decisions

- Registries. Growth in `init` functions and package-level initializers fills
  a registry once at startup and is not reported, the boundary the ticket
  asks for.
- Escapes. A variable that leaves the package's direct uses may be shrunk by
  code the rule does not see, so it is not reported. This keeps the rule
  sound at the cost of missing leaks through helpers.
- Exported variables are skipped, because another package may clear them.
- Test files do not count. A test that clears a cache between cases does not
  bound the cache in production, so shrinking in a `_test.go` file is
  ignored, and test files are not reported.
- Bounded keys. A map keyed by a small fixed set, such as an enum or the types
  a program declares, only grows to that size. The rule cannot tell, so it
  joins the opt-in `restriction` preset rather than a default one.
- Buffered channels. The ticket also names buffered channels used as unbounded
  queues. A channel's buffer is fixed when it is made, so a channel cannot
  grow; a queue that grows is a slice or map, which this rule already covers.
  No channel form is added.

## Sources

- `sync.Map` documentation: an entry stays until it is deleted.
- The Go specification for maps and `append`: neither releases entries or
  backing storage on its own.

## Fixture

`internal/rulecatalog/grow_only_package_state_test.go`.

Positives: a map grown by element assignment, a slice grown by append, a map
grown by `++` and `+=`, a `sync.Map` grown by `Store` and a `*sync.Map` grown
by `LoadOrStore`, each with only reads elsewhere.

Near misses: maps shrunk by `delete` and `clear`, slices reset to `nil` and
re-sliced, a registry filled in `init`, a map passed to a function, a map
assigned to another variable, a slice whose address is passed, a `sync.Map`
with `Delete`, a read-only map literal, an exported map, and slice element
assignment, which does not grow the slice. A map cleared only in a test file
is still reported.

## False-Positive Boundary

Within its contract every report is state that only grows. It is not a defect
when the keys come from a bounded set, which is why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over the 12 modules in the application monorepo and the 139
golib modules found one report:

| Location | Class |
| --- | --- |
| `golib/go-jsonrpc/server.go:24` `parameterNames` | intended: a `sync.Map` cache keyed by the program's parameter types, a bounded set |

Three golib modules did not load in that checkout because of in-progress
cross-module changes: `go-identity/oauth`, `go-identity/reference` and
`go-passkey`. The package analysis is built once per package and walks each
function body once.

## Preset

The rule joins `restriction`. Its reports are real grow-only state, but a
bounded key set makes many of them safe, so a project opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and the package's syntax. It visits files, skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
