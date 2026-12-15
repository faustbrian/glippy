# Forbidden Type In Package Rule Admission, 2026-12-04

## Defect

Package responsibilities drift when a type that belongs elsewhere shows up in
a package that should not hold it:

```go
package model // example.com/app/users/model

type User struct {
	mu sync.Mutex
	db *sql.DB
}
```

A model package that owns a mutex or a database handle has taken on
synchronization or storage. Import boundaries cannot stop this when the
package may import `sync` or `database/sql` for other reasons. This is the
"the `model` package never contains a `sync.Mutex`" constraint from Tit
Petric's structural-guard tooling, tracked in DEVELOP-6491.

## Existing Coverage

The compiler and `go vet` accept the code. `architecture/import-boundary`
restricts which packages a package may import, not which types it uses, and
`api/forbidden-call` matches calls, not type references. No Glippy rule
covers it.

## Contract

`architecture/forbidden-type-in-package` is a native `policy` rule configured
by `[lint.policy] forbidden-types`:

```toml
[[lint.policy.forbidden-types]]
packages = ["example.com/app/{package}/model"]
types = ["sync.Mutex", "sync.RWMutex"]
reason = "models are plain values"
```

A package pattern is an import path whose segments are literal, `*` (any one
segment), or `{package}` (any one segment), optionally ending in `/...` for
the package and every package below it. The one-segment wildcards extend the
exact and `/...` patterns of the ported go-analysis rules, because a
structural rule names the same role in every domain package. `{package}` is
accepted here so the later package-layout rule can share the pattern grammar.
Types are written as `import/path.Name`.

In a matching package, the rule reports:

- every identifier or selector that names a forbidden type, directly or
  through an alias, including an alias of a composite or instantiated type
  such as `type LockPtr = *sync.Mutex`, at the reference; and
- every variable declared without a type expression (`:=`, `var x = ...`,
  and `range` with `:=`) whose inferred type uses a forbidden type through
  pointers, slices, arrays, maps, channels, function parameters and results,
  type arguments, or anonymous struct fields, unless the initializer already
  names that type.

Entries may overlap; their types are unioned and the first matching entry's
reason is quoted. The empty policy reports nothing.

Validation rejects an entry without packages, types, or a reason, an invalid
pattern, a type without an import path or with an invalid name, whitespace or
backslashes in a pattern or type path, `unsafe.Pointer` (not a named type;
`security/no-unsafe` covers it), a duplicate type in one entry, and more than
1024 entries or list items. A pattern names whole segments, so
`example.com/*/model` does not match `example.com/app/users/model`.

## Near Misses

Each has a fixture: packages that match no pattern, a struct from another
package that embeds a forbidden type, `sync.Once` when only `sync.Mutex` is
forbidden, type parameters, explicitly typed variables, blank identifiers,
redeclared variables in `:=`, and a configured type that does not exist.

## False-Positive Boundary

A report is an exact use of a configured type in a configured package, so
every report is a policy violation by construction. A reviewed exception
needs a reasoned suppression or a path override.

## Preset, Tier, And Exclusions

The rule belongs to the opt-in `policy` group, which is selectable only by
exact rule ID, defaults to `warn`, runs at the types tier through the policy
analyzer adapter, analyzes generated files, and never analyzes test files,
like every policy rule (ADR 0023).

## Fix

No fix is offered. Where the state or behavior belongs is a design decision.

## Frequency, Cost, And Dogfood

A read-only run on the ten Go applications in the private monorepo and the
93 golib modules, forbidding `sync.Mutex`, `sync.RWMutex`, `database/sql.DB`,
`Tx` and `Rows`, and `net/http.Request`, `ResponseWriter` and `Client` in
every `domain/...` and `model/...` package, reported nothing. One golib
module failed to type-check under its committed workspace, which is filed
separately; it is not a rule finding. The rule is preventive for our code.

Each matching package costs one syntax walk with constant work per node and a
bounded type walk per untyped variable declaration. Non-matching packages
cost one pattern match per configured pattern.

## Compatibility

This is a new opt-in policy rule and a new optional `[lint.policy]` key. It
changes no existing rule, default, or configuration identity for projects
that do not set `forbidden-types`, so it is a minor change.
