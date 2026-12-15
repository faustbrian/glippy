# Pooled Value Escape Rule Admission, 2026-12-04

## Defect

A value given back to a `sync.Pool` belongs to the pool. Any goroutine can
take it with `Get`, reset it, and overwrite it:

```go
func stack() []byte {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(buf)
	buf.Reset()
	// write the trace into buf
	return buf.Bytes()
}
```

The deferred `Put` runs before the caller sees the result, so the returned
slice shares memory with a buffer the pool already owns. A concurrent `stack`
call can reset and overwrite it while the caller still reads it. This is the
Go form of a use-after-free, which Miri reports in Rust and the borrow checker
rejects. It ranks first in the [strict rules survey](strict-rules-survey-2026-12-03.md)
because the prototype found this exact defect in production code, now tracked
as DEVELOP-6420.

## Existing Coverage

The compiler and `go vet` accept the code. Staticcheck SA6002 and Glippy's
`sync-pool-non-pointer` only check that pooled values are pointers. The race
detector reports the defect only when a test happens to run two pool users
concurrently. No Glippy rule follows a value after its `Put`.

## Contract

The rule tracks local variables passed directly to `(*sync.Pool).Put`. It
reports:

- after `defer pool.Put(x)`, or a deferred function literal with a top-level
  `pool.Put(x)` that no earlier statement of the literal can skip by
  returning, jumping, or panicking, a result of a later `return` in the same
  block, or nested in it, that aliases `x`, unless `x` is assigned between the
  defer and the return; and
- after a `pool.Put(x)` statement, when `x` has a pointer, slice, or map
  type, the first later read of `x` or an alias in the following statements
  of the same block. The scan stops at the first assignment of `x`, even one
  nested in a loop or branch, and at a return or a labeled statement. `len`
  and `cap` calls are not reads.

An alias is `x` itself when its type is a pointer, slice, or map; a slice
expression or dereference of an alias; the `Bytes` or `AvailableBuffer`
result of an alias of a pooled `*bytes.Buffer`; or a local variable whose every
assignment is an alias of the same `x`, made after `x` was last assigned.
Aliases of aliases resolve, and `view = view[:n]` keeps `view` an alias.
Parameters, named results, and variables that a nested function literal
assigns or takes the address of have values that source order cannot track,
so they are neither pooled variables nor aliases. The diagnostic points at the
aliasing expression and relates the `Put` call.

## Near Misses

These do not report, and each has a fixture: copies such as
`bytes.Clone(buf.Bytes())`, `buf.String()`, and `string(buf.Bytes())`;
scalar results such as `buf.Len()`; a variable reassigned after the defer;
a `Put` guarded by a condition inside the deferred literal, or after an early
return in it, as in an ownership hand-off; a defer in another branch or after
the return; returns inside nested function literals; a `Put` method on a type
other than `sync.Pool`; fields and package variables passed to `Put`; array
values; a `Put` after the last use; a variable reacquired after an immediate
`Put`, directly or inside a later loop or `if`; a `Get` and `Put` per loop
iteration; an alias variable that is also assigned something else, assigned
in a closure, a parameter, a range variable, or taken before the pooled
variable got its pooled value; `len` and `cap` after an immediate `Put`; a
labeled statement after the `Put` and its return; and slices of a pooled
string.

## False-Positive Boundary

A report is a proven alias of memory the pool owns when the caller or the
next statement reads it. A false positive needs a pool that no other
goroutine uses, which defeats the pool's purpose; such code needs a reasoned
suppression.

## Preset

The defect is incorrect behavior, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category. Promotion to the
default preset is a separate change that needs the release-note and noise
evidence the policy requires.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `(*sync.Pool).Put`, `*bytes.Buffer`
methods, and local variables. Source order within one function is enough for
its contract, so it does not request a CFG. It visits function declarations
and literals, skips generated files and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether to copy the data or move the `Put` is a program
decision.

## Frequency, Cost, And Dogfood

The survey prototype found one hit. Running the implemented rule over every
module of the external application codebase's applications and the reusable
`go-*` modules reported exactly that hit, `go-queue`'s `stack` in
`recovery.go`, a true positive tracked as DEVELOP-6420, and nothing else. One
module did not type-check in the local workspace and was skipped, as the rule
skips any package with type errors.

Each visited function costs one walk over its body plus one walk per
immediate `Put` over the statements that follow it, with no extra package
loading. The focused benchmark is `BenchmarkPooledValueEscapePackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.

## Promotion To Correctness, 2026-12-12

DEVELOP-6724 gathers the noise evidence this record asks for. A
read-only run on 2026-12-12 over 248 Golib modules, seven of which did
not load, and nine private application modules reports one finding, the
go-queue `stack` defect this record already names, in a stale local
checkout; it is fixed on go-queue's main under DEVELOP-6420, so the rule
reports nothing on current code and has no false positive. On
go-identity, a default-profile run without the cache took 3.0 seconds
before the promotion and 2.7 seconds after, and 1.0 second warm in both,
so the added rules cost nothing measurable.

The rule now belongs to both `correctness` and `suspicious`, so
configurations that select only `suspicious` keep it. The release notes
of the next minor release must announce it as an adoption-affecting
change: projects on the `default` and `recommended` profiles see its
findings for the first time and can allow it with
`-A pooled-value-escape` while they fix them. The roadmap lists it under
Pending Adoption-Affecting Changes.
