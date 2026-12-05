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
two or more targets: an `error` variable, and at least one other variable or
field, the value being initialized. It reports the error target when:

- the error variable is declared outside the function that calls `Do`, as a
  package variable or one captured from an outer function, so it outlives
  each call;
- the same file reads the variable outside the literal.

Test files are skipped.

## Near Misses

Each has a fixture and does not report:

- **Finalization:** a `Close` that keeps only its error, such as
  `once.Do(func() { closeErr = closer() })`. Callers of an idempotent
  `Close` are meant to see the first result again.
- **Per-call variable:** an error declared in the function that calls `Do`,
  which is fresh on every call.
- **Unread error:** an error that nothing reads outside the literal.
- **Local error:** an error declared inside the literal.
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

A cached transient error is an availability defect, but adding a rule to
the default `correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve `sync.Once`, the variables and their error
type. It visits each file once, skips generated files, test files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Whether to retry, back off, or cache a permanent failure
is a decision the author has to make.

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

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
