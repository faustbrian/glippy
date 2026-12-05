# Leaked Guarded State Rule Admission, 2026-12-05

## Defect

A method that locks its struct's mutex and returns one of the struct's
slice or map fields hands out the very data the lock guards:

```go
func (c *cache) Keys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.keys
}
```

The lock is released on return, but the caller keeps the same backing array
or map. When another method later appends under the lock, or writes a map
entry, the caller's reads race with it. For maps the runtime can abort with
"concurrent map read and map write". The race detector only catches it when
a test exercises both sides at once. DEVELOP-6611 lists the case.

## Existing Coverage

`copied-lock`, `deferred-lock`, `lock-not-released`, `unlock-without-lock`,
`lock-held-across-blocking-call`, `lifecycle/lock-across-call`,
`mixed-atomic-access` and `mutex-as-queue` cover other lock misuse. None
looks at guarded data escaping through a return. Staticcheck and `go vet`
don't either.

## Contract

The rule looks at the methods of a file whose receiver has a name, and
follows the receiver's `sync.Mutex` and `sync.RWMutex` fields, named or
embedded, in source order: `Lock` or `RLock` marks one held, and a call to
`Unlock` or `RUnlock` that is not deferred releases it.

A field of the receiver is guarded when some method in the file writes it
while holding one of those mutexes: by assignment, including
`append` assignments, an indexed assignment, an increment, `delete` or
`clear`. The rule reports a return, while a mutex is held, of a guarded
slice or map field of the receiver, or of a slice expression of one.

## Near Misses

Each has a fixture and does not report:

- a copy returned through `slices.Clone` or `maps.Clone`;
- a slice field that nothing writes under the lock, such as configuration;
- a return without the lock, or after an explicit unlock;
- a scalar field;
- a return while another value's mutex is held.

## False-Positive Boundary

A guarded field returned under the lock is shared with the caller, and that
is a race unless every caller treats it as read-only and no writer replaces
elements in place. Code that documents such a contract can suppress the
report with its reason. The guard requirement removed the two hits an
unguarded version found, both test fakes returning a configured response.
Fields written in other files, through helpers or only at construction are
not counted as guarded, so those leaks are missed.

## Preset

A data race is a correctness defect, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the exact `sync` methods and the fields. It
visits each file once, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Returning a copy changes allocation and the semantics
callers may rely on.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported nothing, and neither does Glippy
itself. The rule is preventive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
