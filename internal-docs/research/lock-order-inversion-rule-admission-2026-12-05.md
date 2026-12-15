# Lock Order Inversion Rule Admission, 2026-12-05

## Defect

When one function locks mutex A and then B while another locks B and then
A, two goroutines running them at the same time can each take one lock and
wait forever for the other:

```go
func (s *store) move() {
	s.accounts.Lock()
	defer s.accounts.Unlock()
	s.ledger.Lock()
	// ...
}

func (s *store) audit() {
	s.ledger.Lock()
	defer s.ledger.Unlock()
	s.accounts.Lock()
	// ...
}
```

The deadlock needs the two orders to overlap, so it shows up under load
and rarely in tests. The usual discipline is one global order per pair of
locks. DEVELOP-6611 lists the case.

## Existing Coverage

`lock-held-across-blocking-call` and `lifecycle/lock-across-call` report
blocking calls and callbacks under a lock, which can hide this order, but
not the order itself. `go vet` and Staticcheck don't check it; the race
detector does not detect deadlocks.

## Contract

The rule is a package rule. It identifies a mutex by its chain of struct
fields from the value it is reached through: `db.users.Mutex` and
`db.orders.Mutex` are different locks, two instances of one type share
an identity, and a variable that is itself the mutex is its own identity.

It walks every function and function literal in source order:

- `Lock` or `RLock` marks a mutex held, and a non-deferred `Unlock` or
  `RUnlock` releases it;
- the held set is saved before each branch and restored after a branch
  that ends in `return`, `panic`, `continue` or `goto`;
- a `break` records the held set it leaves with. A loop, switch or select
  is left holding only the mutexes held at every exit: each break that
  targets it, labeled or not, each clause that falls out, and the loop
  condition or a switch without a default. A `for {}` without a break never
  falls out;
- a function started by `go` does not run under the caller's locks;
- `TryLock` is not tracked, because it cannot wait.

It records an edge from every held mutex to each newly locked one, and from
every held mutex to each mutex that a directly called function or method of
the package locks itself. A callee that first unlocks one of the caller's
mutexes in a statement of its own body, as an unlock-and-notify helper
does, takes its own locks without holding that one, so that pair gets no
edge. An unlock inside a branch, such as an abort path that unlocks and
returns, doesn't count, because the other path still locks under the
caller's mutex. When both A→B and B→A exist in the package, it
reports every site of both edges. The opposite site is linked as related
information in the same file, and named by file and line in another.

## Near Misses

Each has a fixture and does not report:

- two functions that take the same pair in the same order;
- locks taken one after another, with the first released in between;
- two instances of one type, as in a transfer between two accounts;
- two fields of one type, `db.users` and `db.orders`, each paired with a
  third lock in opposite orders, including fields of a generic `SafeMap`;
- a lock held in a branch that returns before the second lock;
- a callee started with `go` while a lock is held;
- an inversion that starts with `TryLock`;
- a lock released before a `break`, a labeled `break` out of nested loops,
  or a `break` from a switch clause, followed by a second lock;
- a `publish` that calls an `unlockAndNotify` helper releasing the lock
  before taking another;
- a `flushing` method whose `flush` callee, inside one branch, releases the
  caller's lock, takes another and re-locks.

The positive fixtures cover named, embedded, read-write and package-level
mutexes, an inversion through a call, one inside a function literal, and a
lock deferred in a branch that falls through. A separate positive has a
callee that releases the caller's lock only in an abort branch that returns
and then takes another lock after it. A test asserts that each
finding links the opposite site.

## False-Positive Boundary

An inversion is a deadlock only if both paths can run at the same time.
Code that runs one path only before any goroutine starts, or only under a
third lock, can't deadlock, and needs a reasoned suppression. Calls are
followed one level deep. A callee's locks count as taken under the caller's,
except where the callee has released the caller's mutex first, by an
`Unlock` in a statement of its own body or of a block whose later
statements take the lock. An unlock in a branch does not reach locks taken
after that branch. A re-lock of the released mutex in the same block is not
modeled, so locks taken after it still count as released.

## Preset

A deadlock is a correctness defect, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

The corpus has no reviewed real occurrence. As with [`timer-channel-len`](timer-channel-len-rule-admission-2026-12-04.md),
the rule is admitted as preventive: two orders of the same pair of locks in
one package is the deadlock's precondition by definition, and the identity,
branch and break model keep it to orders the code really takes.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the exact `sync` methods, fields, package
variables and callees, and the whole package to compare functions. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Choosing the order to keep is a design decision.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported nothing, and neither does Glippy
itself. A first draft reported `go-cache/load_internal_test.go:264`. It
treated `go c.runLoad(...)`, started while `loadMu` is held, as a call made
under the lock, so it saw an order `loadMu` then `flight.mutation` that the
test inverts on purpose. A started goroutine doesn't hold its caller's
locks, so the current rule doesn't report it. That finding was a false
positive of the draft, and go-cache is unchanged.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
