# Once Cached Error Rule Admission, 2026-12-05

## Defect

A function passed to `sync.Once.Do` runs once. When it initializes a value
and stores the initialization error in a variable that later callers read,
the first error is kept for the life of the process:

```go
func Connect() (*Client, error) {
	clientOnce.Do(func() {
		client, clientErr = dial(address)
	})
	return client, clientErr
}
```

A network blip, a slow credential store or an unavailable configuration
service during the first call then fails every later request until the
process restarts, although the code reads as if each caller connects.
DEVELOP-6621 lists the case next to the panicking `sync.Once`.

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept the code, and no Glippy rule
covers it.

## Contract

Inside a function literal passed directly to `sync.Once.Do`, not counting
nested literals, the rule looks for an assignment of one call's results to
two or more targets: an `error` variable, and at least one other variable
or field, the value being initialized. It reports the error target when:

- the error variable is declared outside the function that calls `Do`;
- the error variable lives at least as long as the Once value's root: a
  package variable always does, and a local one must be declared in a
  scope that encloses the root's declaration;
- the same file reads the variable outside the literal.

A file that assigns a new value to the Once, as in `once = sync.Once{}`,
`*o = sync.Once{}` or `s.once = sync.Once{}`, retries after a failure, so
its `Do` calls are skipped. So is a `Do` on a Once inside a value the file
replaces, such as `l = lazy{}`, `lf = lazyField{}` or a method's
`*s = svc{}`: every field on the way to a Once the replaced type holds
counts as reset. Assigning a new `*sync.Once`, as in
`s.once = new(sync.Once)`, resets it too, and `l.Once = sync.Once{}` resets
a promoted `Do`. Test files are skipped too. A cached call that passes the context of
the function calling `Do` is left to the narrow form,
`once-cached-context-error`, which has its own record; a detached or
stored context stays here.

`sync.OnceValue` and `sync.OnceValues` are out of scope: they also cache an
error, but they return it explicitly, so the caching is visible.

Once detection follows the method: a `Do` promoted from an embedded
`sync.Once`, or called on an alias of it, is recognized. A user type's own
`Do` and a `Do` called through an interface are not.

## Near Misses

Each has a fixture and does not report:

- **Finalization:** a `Close` that keeps only its error, such as
  `once.Do(func() { closeErr = closer() })`. Callers of an idempotent
  `Close` are meant to see the first result again.
- **Per-call variable:** an error declared in the function that calls `Do`,
  which is fresh on every call.
- **Shorter-lived error:** a local error with a package-level Once, which is
  fresh for each outer call.
- **Unread error:** an error that nothing reads outside the literal.
- **Local error:** an error declared inside the literal.
- **Reset Once:** a Once the file resets after a failure, directly, through
  a replaced struct variable or `*s` in a method, or by assigning a new
  `*sync.Once`.
- **Other Do methods:** a user type's `Do` and a `Do` through an interface.
- **Test fixture:** a fixture cached in a `_test.go` file.

## False-Positive Boundary

The rule cannot tell whether the failure is transient. Parsing embedded data
always fails the same way, and caching that error is correct; such code
still matches the shape and needs a reasoned suppression. The first version
of the rule reported every captured error assigned in `Do`, and 9 of its 13
hits in the corpus were idempotent `Close`, `Shutdown` and settlement
wrappers or per-call named results. Requiring an initialized value beside
the error, and a variable that outlives the call, removed all of them.

## Preset

Both findings in the corpus are intended, and the
[roadmap](../../docs/rule-roadmap.md) admits a rule to `suspicious` only with
reviewed real occurrences of the defect. Whether a cached failure is a
defect depends on whether it can be transient, which the rule can't see,
so it is admitted to the opt-in `restriction` preset with the correctness
category. The part of the class where caching is a defect by construction,
a call that takes the calling function's own context, is admitted to
`suspicious` as `once-cached-context-error`.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `sync.Once`, the variables and their error
type. It visits each file once, skips generated files, test files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Whether to retry, back off, or cache a permanent failure
is a decision the author has to make. The documented alternative keeps the
value only after it succeeds, under a mutex, so a failed attempt is retried
by the next caller; `sync.OnceValues` would cache the error just the same.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported one finding, and Glippy itself one:

- `go-barcode/gs1/element.go:248` caches the result of parsing the embedded
  GS1 syntax dictionary. The parse is deterministic, so caching its error
  is intended.
- Glippy's `internal/cli/cache.go:209` hashes its own executable once per
  process to build the development cache identity. A read failure would be
  kept for the rest of one short CLI run, which is intended.

Neither is a defect.

## Compatibility

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.

