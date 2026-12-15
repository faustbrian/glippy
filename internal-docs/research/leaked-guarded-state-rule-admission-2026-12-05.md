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
- a truncation `f = f[:k]` or `f = f[0:k]`, with no max bound.

Replacing the whole field, by copy-on-write or lazy initialization, is not
an in-place change. A caller holding the old slice header or map keeps
seeing the old data, so it doesn't race. An in-place write that follows a
replacement written directly in the method body changes the new value, so
it doesn't count; a replacement inside a branch, such as
`if f == nil { f = make(...) }`, may not run, so a later write still
counts. Appending, as in `f = append(f, v)`, and reslicing the field, as in
`f = f[1:]`, keep the same array, so they replace nothing and later
in-place writes still count. `f = append(f[:0], v...)` overwrites the
array and counts as an in-place write itself.

The rule reports a return, while a receiver mutex is held, of a guarded
slice or map field of the receiver, or of a slice expression of one. The
message names the mutex that guards the field when it is held.

## Near Misses

Each has a fixture and does not report:

- a copy returned through `maps.Clone`;
- a field only appended to, replaced copy-on-write, or initialized lazily;
- a map cloned and then written by index in the same method, also inside
  a switch case, since a replacement covers the rest of its own statement
  list;
- a slice rebuilt with `f = append(f[:0:0], ...)` and then written by index;
- a FIFO queue that drops its head with `f = f[1:]` and writes nothing in
  place;
- a reload through a three-index slice followed by an append;
- a field changed in place only by a method in another file;
- configuration nothing writes;
- a return after an explicit unlock, or after a branch that locked,
  unlocked and returned.

The positive fixtures cover a map written by index, a slice sorted in place
and returned as a slice expression, and a slice truncated under an embedded
mutex. They also cover writes after a lazy initialization, after
`f = append(f[:0], ...)` and after `f = f[1:]`, and writes after
`f = g[:n]`, `f = slices.Clip(f)` and `f = append(g[:0], ...)`, which all
keep an existing array.

## False-Positive Boundary

A guarded field returned under the lock races whenever a caller reads it
while another goroutine changes it in place under the lock. Code where the
two can't overlap, such as a type used by one goroutine at a time, needs a
reasoned suppression. Fields changed in place only in other files, through
helpers, or only at construction are not counted as guarded, so those
leaks are missed.

## Preset

The rule is admitted to the opt-in `restriction` preset with the
correctness category. Review found copy-on-write and queue shapes that
looked like in-place writes three times in a row. The guard model now
excludes each one it knows, but whether a field is changed in place can
depend on code the rule doesn't follow, so the rule is opt-in rather than
a `suspicious` default.

The corpus has no reviewed real occurrence. As with [`timer-channel-len`](timer-channel-len-rule-admission-2026-12-04.md),
the rule is admitted as preventive: a guarded field returned under its lock
races by construction with the in-place writes that make it guarded.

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

This is a new opt-in rule in the restriction preset and does not change the
default preset or any existing rule, so it is a minor change.

