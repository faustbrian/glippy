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
or map. When another method later changes that array or map in place under
the lock, for example by writing an element, sorting, deleting or
truncating, the caller's reads race with it. For maps the runtime can abort with
"concurrent map read and map write". The race detector only catches it when
a test exercises both sides at once. DEVELOP-6611 lists the case.

## Existing Coverage

`copied-lock`, `deferred-lock`, `lock-not-released`, `unlock-without-lock`,
`lock-held-across-blocking-call`, `lifecycle/lock-across-call`,
`mixed-atomic-access` and `mutex-as-queue` cover other lock misuse. None
looks at guarded data escaping through a return. Staticcheck and `go vet`
don't either.

## Contract

The rule looks at the methods of a file whose receiver has a name. It
follows the receiver's `sync.Mutex` and `sync.RWMutex` locks, named or
embedded and reached through its fields, in source order:

- `Lock` or `RLock` marks a mutex held, and a call to `Unlock` or `RUnlock`
  that is not deferred releases it;
- the held set is saved before each branch and restored after a branch
  that ends in `return`, `panic`, `break`, `continue` or `goto`.

A field of the receiver is guarded when some method in the file changes it
in place while holding one of those mutexes. In-place changes are:

- an indexed assignment or increment, such as `f[i] = v` or `f[k]++`;
- `delete`, `clear` or `copy` with the field first;
- an in-place `slices`, `sort` or `maps` call, such as `slices.Sort(f)`;
- a truncation such as `f = f[:k]`.

Replacing the whole field (copy-on-write), appending, and lazy
initialization are not in-place changes. A caller holding the old slice
header or map keeps seeing the old data, so they don't race with it.

The rule reports a return, while a receiver mutex is held, of a guarded
slice or map field of the receiver, or of a slice expression of one. The
message names the mutex that guards the field when it is held.

## Near Misses

Each has a fixture and does not report:

- a copy returned through `maps.Clone`;
- a field only appended to, replaced copy-on-write, or initialized lazily;
- a field changed in place only by a method in another file;
- configuration nothing writes;
- a return after an explicit unlock, or after a branch that locked,
  unlocked and returned.

The positive fixtures cover a map written by index, a slice sorted in place
and returned as a slice expression, and a slice truncated under an embedded
mutex.

## False-Positive Boundary

A guarded field returned under the lock races whenever a caller reads it
while another goroutine changes it in place under the lock. Code where the
two can't overlap, such as a type used by one goroutine at a time, needs a
reasoned suppression. Fields changed in place only in other files, through
helpers, or only at construction are not counted as guarded, so those
leaks are missed.

## Preset

A data race is a correctness defect, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

The corpus has no reviewed real occurrence. The rule is admitted anyway
because, with guard writes limited to in-place changes, every finding hands
out data that another method changes under the lock while the caller reads
it without the lock: a race by construction, not a style preference. The
[roadmap](../rule-roadmap.md) asks for that reason when no occurrence
exists.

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
itself. A first draft with no guard requirement reported two test fakes
that return a configured response; requiring a guard write removed both,
and limiting guards to in-place changes keeps the result at zero. The rule
is preventive.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
