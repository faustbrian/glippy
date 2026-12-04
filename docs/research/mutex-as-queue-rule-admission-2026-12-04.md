# Mutex As Queue Rule Admission, 2026-12-04

## Defect

A struct field that one function appends to and another, on a different
goroutine, takes items out of, both under the same mutex, is a queue built
from a lock:

```go
func (b *batcher) Add(item Item) {
	b.mu.Lock()
	b.pending = append(b.pending, item)
	b.mu.Unlock()
}

func (b *batcher) run() {
	for range time.Tick(time.Second) {
		b.mu.Lock()
		batch := b.pending
		b.pending = nil
		b.mu.Unlock()
		b.send(batch)
	}
}
```

The consumer has to poll, or pair the mutex with a condition variable, to
learn that items arrived. The producer cannot be slowed down when the
consumer falls behind, so the backlog grows without bound, and every access
must remember to lock. A channel is that queue: a send hands an item over,
a receive blocks until one arrives, a buffer bounds the backlog, and close
ends the stream.

Our concurrency policy, adopted in DEVELOP-6422 from spf13's
[go-skills](https://github.com/spf13/go-skills/blob/383c2f8/go/SKILL.md),
is to pass data over channels and keep mutexes for guarding state. The
[expert guidance survey](go-expert-guidance-2026-12-04.md) notes that
[Go Wiki: Use a sync.Mutex or a channel?](https://go.dev/wiki/MutexOrChannel)
leaves the general choice open, so only this queue shape is enforced, in
the nursery.

## Existing Coverage

The compiler, `go vet`, staticcheck, and the golangci-lint floor do not
report it. No Glippy rule does.

## Contract

The rule is package-wide. Within each function and function literal it
follows `Lock` and `RLock` calls on a `sync.Mutex` or `sync.RWMutex` field,
named as in `s.mu.Lock()` or embedded as in `s.Lock()`, in source order: the
mutex is held until a call to `Unlock` or `RUnlock` that is not deferred.
While the mutex is held, it records operations on slice and map fields of
the same struct value path:

- a fill: `s.q = append(s.q, ...)` on a slice, or `s.q[key] = value` on a
  map; and
- a drain: `s.q` assigned `nil`, an empty composite literal, `make`, or a
  slice of itself, or passed to `clear`, in a function that also reads
  `s.q` other than through `len` or `cap`, as in `batch := s.q`, `s.q[0]`,
  or `range s.q`.

It reports a drain, with the fill as a related location when they share a
file, when:

- a fill of the same field under the same mutex is in another function;
- the filling or the draining function is started by a `go` statement in
  the package, as a function literal or a package function or method, or
  is called directly from such a function; and
- the drain repeats: it is inside a `for` or `range` loop, or its function
  is called inside a loop of a started goroutine.

## Near Misses

These do not report, and each has a fixture: a fill and a drain with no
goroutine in the package; a fill and a drain in the same function; a drain
under a different mutex than the fill; a reset that does not read the field,
which discards rather than consumes; a reset outside the lock; a reset that
only reads the length; and a list emptied once at shutdown by a goroutine.
Positive fixtures cover a batcher drained by a ticker loop through a
directly called method, a FIFO popped with `q = q[1:]` in a goroutine loop
under an embedded mutex with a deferred unlock, a map cleared with `clear`,
and a slice reset with `q[:0]` under an `RWMutex`.

## False-Positive Boundary

A report is a field passed between goroutines under a lock. It is intended
when the consumer must take the whole backlog at once and a channel would
need an extra drain loop, or when the producer must never block. Those need
a reasoned suppression. The source-order lock tracking approximates branches
and early unlocks.

## Preset

The rule joins the `nursery` preset with the maintainability and suspicious
categories, as DEVELOP-6422 asks, because the lock and goroutine tracking
are approximations that real code has not yet exercised.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify mutex methods, fields, and builtins. It
walks each file of the package once to index functions and go statements
and once per function for lock state, skips generated files and packages
with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Replacing the field with a channel changes the type's
API and its blocking behavior.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's applications and
the reusable `go-*` modules reports nothing. A first version without the
repeated-drain condition reported one site: go-lease's service adapter
manager appends acquired leases under its mutex and a shutdown goroutine
empties the list once to release them. That is state, not a queue, so the
rule now requires the drain to repeat. The rule is preventive.

The focused benchmark is `BenchmarkMutexAsQueuePackageAnalysis`.

## Compatibility

This is a new rule in the nursery preset and does not change the default
preset or any existing rule, so it is a minor change.
