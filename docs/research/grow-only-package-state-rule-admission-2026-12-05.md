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
package's non-test files, including package-level initializers:

- code that is not startup code grows it: `m[key] = value`, an assignment
  operator or `++` on a map element, `v = append(v, ...)`, or `sync.Map`
  `Store`, `LoadOrStore` or `Swap`, in a function that does not compare
  `len(v)`;
- nothing shrinks it: `delete`, `clear`, a range statement that assigns to the
  variable, any other assignment such as `v = nil` or `v = v[:0]`, or
  `sync.Map` `Delete`, `LoadAndDelete`, `CompareAndDelete` or `Clear`;
- it never escapes direct use: it is not passed to a function, assigned to
  another variable, returned, stored in a composite literal, addressed or used
  as a method value.

## Decisions

- Startup code. Growth in `init` functions, in package-level initializers, and
  in unexported functions whose every reference is a direct call from
  startup code or from a package-level initializer fills a registry once and
  is not reported. A function literal that is not called in place, such as a
  handler registered in `init`, and a function started there with `go`, run
  later and are not startup code. Growth through an
  exported function, such as a `Register` that other packages call at their
  own startup, is still reported, because the rule cannot see who calls it.
- Initialization. Assigning `make(...)`, `new(...)`, a composite literal or
  its address at startup, or under an `if v == nil` or `if nil == v` guard,
  creates the collection rather than shrinking it. Elsewhere such an assignment replaces the contents and counts as a
  shrink.
- Bounds. A function that compares `len(v)` with `<`, `<=`, `>` or `>=` is
  treated as checking the size before it adds, so its growth does not count.
- Escapes. A variable that leaves the package's direct uses may be shrunk by
  code the rule does not see, so it is not reported. Package-level
  initializers count too: a closure stored in a package variable that resets
  the state, or a pointer to the state, are seen.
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
- `sync.Map` method names count only when the receiver is a `sync.Map`.

## Sources

- `sync.Map` documentation: an entry stays until it is deleted.
- The Go specification for maps and `append`: neither releases entries or
  backing storage on its own.

## Fixture

`internal/rulecatalog/grow_only_package_state_test.go`.

Positives: a map grown by element assignment, a slice grown by append, a map
grown by `++` and `+=`, a `sync.Map` grown by `Store` and a `*sync.Map` grown
by `LoadOrStore`, each with only reads elsewhere; a map grown by a handler
registered in `init`; a slice grown by a goroutine started in `init`; a map
made in `init` and grown by a login function; a lazily initialized cache
under `if cache == nil` and one under `if nil == lazy`; a map grown by a
helper started with `go` in `init`; a map
grown by a helper called only from a closure stored in a package variable; and `sync.Map` pointers set with `new` and
`&sync.Map{}` in `init` and grown later. A map cleared only in a test file is still reported.

Near misses: maps shrunk by `delete`, including from a second non-test file,
and by `clear`; slices reset to `nil`, re-sliced, and reset with `s[:0]`; a
map replaced with `make` outside startup; a registry filled in `init`, one filled by
an unexported helper called only from `init`, and one filled by a helper
called from a package-level initializer; a growth guarded by a
`len` comparison; a map reset by a closure stored in a package variable and a
slice whose address is stored in one; a map passed to a function, a map
assigned to another variable, a slice whose address is passed; `sync.Map`s
shrunk by `Delete`, `LoadAndDelete`, `CompareAndDelete`, `Clear` and a
`Range` that deletes; a range statement that assigns to the variable; a
read-only map literal; an exported map; and slice element assignment, which
does not grow the slice.

## False-Positive Boundary

Within its contract every report is state that only grows. It is not a defect
when the keys come from a bounded set, which is why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found one report:

| Location | Class |
| --- | --- |
| `golib/go-jsonrpc/server.go:24` `parameterNames` | intended: a `sync.Map` cache keyed by the program's parameter types, a bounded set |

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/reference` loads with `GOWORK=off` and reports nothing. `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` do not load; read by hand,
neither declares a package-level map, slice or `sync.Map` that grows. The
package analysis is built once per package and walks each function body and
initializer once.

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
