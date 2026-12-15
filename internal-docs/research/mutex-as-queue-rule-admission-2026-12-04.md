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

func (b *batcher) Start() { go b.run() }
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
named as in `s.mu.Lock()` or embedded as in `s.Lock()`, through the
function's branches, as the 2026-12-13 section below describes: a mutex is
held where every path to the operation holds it.
When several mutexes of the same path are held, the first one locked guards
the queue, and releasing an inner one keeps it held. A
mutex held as a `sync.Locker` is not tracked. Fields of a generic type are
matched through their generic origin, so methods with different receiver
instances agree.
While the mutex is held, it records operations on slice and map fields of
the same struct value path:

- a fill: `s.q = append(s.q, ...)` on a slice, or `s.q[key] = value` on a
  map; and
- a drain: `s.q` assigned `nil`, an empty composite literal, `make`, or a
  slice of itself, or, for a map, passed to `clear`, in a function that also reads
  `s.q` other than through `len` or `cap`, as in `batch := s.q`, `s.q[0]`,
  or `range s.q`.

It reports a drain, with a fill in the same file as a related location when
there is one, when:

- a fill of the same field under the same mutex is in another function;
- the filling or the draining function is started by a `go` statement in
  the package, as a function literal or a package function or method, or
  is called directly from such a function; and
- the drain repeats: it is inside a `for` or `range` loop, or its function
  is called inside a loop of a started goroutine.

## Near Misses

These do not report, and each has a fixture that passes every other
condition: a fill and a repeated drain with no goroutine in the package; a
fill and a drain only in the same function; a drain under a different mutex
than the fill; a reset that does not read the field, which discards rather
than consumes; a reset that only reads the length; a drain after an
explicit unlock; a mutex held as a `sync.Locker`; `clear` on a slice, which
keeps its length; and a list emptied once at shutdown by a goroutine.
Removing any one of those conditions makes its fixture report.
Positive fixtures cover a batcher drained by a ticker loop through a
directly called method, a FIFO popped with `q = q[1:]` in a goroutine loop
under an embedded mutex with a deferred unlock, a map cleared with `clear`,
a slice reset with `q[:0]` under an `RWMutex`, a generic queue whose fill
and drain are in different files, reported without a related location, and
a drain in a test file of a production queue, reported in the test file,
and a drain that locks and releases a second mutex of the same struct first.

## False-Positive Boundary

A report is a field passed between goroutines under a lock. It is intended
when the consumer must take the whole backlog at once and a channel would
need an extra drain loop, or when the producer must never block. Those need
a reasoned suppression.

## Preset

The rule joins the `nursery` preset with the maintainability and suspicious
categories, as DEVELOP-6422 asks. DEVELOP-6422 expected SSA and goroutine
analysis; this rule uses types with branch-aware lock tracking and go
statements followed one call deep instead. Its approximations mostly miss
reports: goroutines started elsewhere are not seen. It can
over-report a single goroutine that fills and drains through two helpers it
starts separately, a free list popped with `q[:n-1]`, or a retention window
trimmed by a ticker. Promotion out of the nursery needs reviewed real
hits.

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

A read-only run over the external application codebase's applications and
the reusable `go-*` modules reports nothing. A first version without the
repeated-drain condition reported one site: go-lease's service adapter
manager appends acquired leases under its mutex and a shutdown goroutine
empties the list once to release them. That is state, not a queue, so the
rule now requires the drain to repeat. The rule is preventive.

The focused benchmark is `BenchmarkMutexAsQueuePackageAnalysis`.

## Compatibility

This is a new rule in the nursery preset and does not change the default
preset or any existing rule, so it is a minor change.

## Branch-Aware Lock State, 2026-12-13

DEVELOP-6422 asked for SSA lock state. The first version followed locks
in source order, which was wrong in both directions:

- It missed the most common batcher shape, an early unlock in a branch
  that returns or continues, as in
  `if len(b.q) == 0 { b.mu.Unlock(); return }`: the unlock released the
  mutex for the drain after the branch.
- It reported drains that run without the fill's mutex: after a
  `select` case or `if` branch that locks with a deferred unlock and
  returns, and in a loop entered holding the mutex whose body releases
  it once.
- It picked the wrong mutex after such a branch, so a drain under a
  second mutex that the fill also holds was missed.

The rule now uses the `lockWalker` that `reentrant-lock`,
`lock-order-inversion`, and `leaked-guarded-state` share, with
`mustHold`: a mutex is held after an `if`, `switch`, `select`, or loop
only when every path that falls out of it holds it, and a branch that
returns, panics, breaks, or continues does not join the code after it.
A new opt-in walker mode, `loopBackEdges`, enters a loop body with only
the mutexes also held at the end of the body and at each `continue`
that targets it, and runs a `for` post statement with the mutexes held
at every one of those points. One quiet pass reaches the fixed point,
because a lock only adds and an unlock only removes a mutex. Each loop
entered holding a mutex gets its own pass, so loops nested `d` deep,
all entered holding one, walk the innermost body up to `2^d` times;
loops entered with nothing held cost nothing extra. The mode also keeps
a mutex at a join only when every path holds it through the same
variable, so `a.mu` locked on one branch and `b.mu`, the same field of
another value, on the other do not count as held. Only this rule
enables the mode, so the other lock rules keep their results.

The walker does not follow `goto` or `fallthrough`, so a function that
uses either is skipped; both are rare in the code this rule targets.
The walker identifies a mutex by its field chain from a variable, so a
mutex or queue reached through an index expression or a call, as in
`p.shards[i].mu`, is no longer tracked; Index Paths below restores
index expressions with a stable index. When two values of one type
are locked at once, only the one locked first counts, because the
walker keeps one entry per field identity. Both only miss reports.

SSA or a control-flow tier does not fit this rule. Package rules run
only in the types tier: the types runner rejects any other requirement
for them, and the control-flow runner accepts only per-file rules. The
tier stays `types`, so `testdata/contracts/v1/rules.txt` and the
adoption profile do not change.

Fixtures cover each case: an early return and a labeled `continue`
from an inner loop before the drain, a `select` case that locks and
returns before a drain under a second mutex, and a queue in a nested
struct are reported. A drain after a `select` case that locks and
returns, a loop that releases a mutex taken before it, an unlock before
`continue`, a lock taken in one branch only, a `goto`, a
`fallthrough`, a mutex reached through an index, until Index Paths
below, branches or loop
iterations that lock the same field of different values, a post
statement reached by a `continue` after an unlock, an inner loop that
unlocks and continues the outer one, nested loops entered holding the
mutex, a `switch` without a default that locks in one case, and a range
over a function are not. Turning off `mustHold`, `loopBackEdges`, the
same-variable join, the post-statement join, continue recording, the
range entry state, the `switch` fall-out without a default, or the
`goto`/`fallthrough` skip each makes a negative fixture report.

A read-only run over 248 Golib modules and nine private application
modules reported no finding before this change and one after: a bounded
observer in go-sequencer whose delivery goroutine pops a slice under a
mutex after an early-unlock emptiness check, the batcher shape the
source-order version missed.

A variable reassigned while it holds the mutex, as in `q = q.next`
under `q.mu`, still counts as holding it through that variable, so a
drain after the reassignment can be reported for a value whose mutex is
not held. Tracking that would need the walker to forget a root on
assignment; the shape is rare in queue code and is left documented.

## Index Paths, 2026-12-13

DEVELOP-7413 restores the sharded queue that the branch-aware walker
stopped reporting, without the old text match. The old version keyed
`p.shards[i].mu` by its source text, so a lock on `p.shards[i]` matched
a drain of `p.shards[i]` after `i` or `p.shards` had changed.

A new opt-in walker mode, `indexes`, lets a lock chain run through an
index expression on a slice or an array. The index must be a constant,
keyed by its value so `p.shards[0]` and `p.shards[first]` agree, or a
local variable that the package never assigns after declaring it and
never takes the address of. Selecting from the variable counts as an
assignment, because it may call a pointer method. Before Go 1.22 a
`range` statement declares one variable that every iteration assigns, so
a goroutine started in the loop can see it change; a range variable is
stable only when its file's version in `types.Info.FileVersions`, which
a `//go:build go1.21` line lowers, is Go 1.22 or later.

An index variable is its own step, so `p.shards[i]` and
`p.shards[j]` are different elements even when `i` and `j` are equal
at run time, which only misses reports. Map indexes, pointers to
arrays, and any other index, such as a call, keep the chain untracked.

The walker forgets a mutex reached through an index wherever its element
may change between the lock and the use:

- at any call other than a builtin that writes nothing, because the
  callee may reassign the slice; `append` writes into its first
  argument's backing array, so `append(p.shards[:i], v)` overwrites the
  locked shard, and `copy` and `clear` write in place;
- at a write, including a `range` assignment, to the variable the chain
  starts from, to anything but a field of the locked element itself, or
  to such a field whose type holds a struct, an array, or a type
  parameter; and
- at an unlock of the same field through another path, as in
  `s := &p.shards[i]; s.mu.Unlock()`, or of a mutex variable, which may
  point at the same mutex.

The same index variable must then reach the queue field, as in
`p.shards[i].queue`. The walker credits a fill or a drain before it
walks the calls inside that same statement, so
`p.shards[i].queue = make([]item, 0, p.resize())` still counts as a
drain under the lock although the call may move the element. Only
`mutex-as-queue` enables the mode, so the other lock rules keep their
results; a `reentrant-lock` fixture that locks `children[i].mu` twice
pins that.

The shard fixture is a positive again: a goroutine per shard that drains
`p.shards[i].queue` under `p.shards[i].mu`, with an early unlock and
`continue`, and a drain of `p.shards[0]` named once by a literal and
once by a constant. Near misses cover a reassigned index, different
indexes for the mutex and the queue, a map index, an index from a call,
the slice reassigned through a dereference, a call that may reassign it,
another element replaced, an unlock through an alias and through a mutex
pointer, a `range` that reassigns the receiver, a write to another
package's variables, a loop that releases an indexed lock taken before
it, an `append` to a prefix of the slice, an index whose address is
taken, an index a goroutine reassigns, an index incremented between the
lock and the drain, `copy` and `clear` on the slice, a write through a
local alias of the slice, and a range variable captured by a goroutine
in a `//go:build go1.21` file.

Removing the stability check, the index identity, the map exclusion,
write forgetting, the root, selector or fallback write checks, call
forgetting, either unlock check, the `indexes` copy in the quiet loop
walk, or the mode itself makes a fixture fail; so does treating `len` as
a writing call, or `append`, `copy` or `clear` as pure, or ignoring
address-taken, incremented, closure-written or pre-1.22 range variables.

Index paths stay out of the other documented limits: a mutex held
through an alias, as in `s := &p.shards[i]; s.mu.Lock()`, is still
matched only through `s`, and goroutines that reassign the slice
concurrently are not modeled, as for every lock this rule follows.

A read-only run of mutex-as-queue, reentrant-lock,
lock-held-across-blocking-call, lock-not-released and
lock-order-inversion over the Golib modules and nine private
application modules found 2 findings, the same as main, with no
differences.
