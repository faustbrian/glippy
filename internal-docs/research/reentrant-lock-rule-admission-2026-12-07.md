# Re-entrant Lock Rule Admission, 2026-12-07

## Candidate

Audit row B5 of DEVELOP-6714. The
[strict rules survey](strict-rules-survey-2026-12-03.md) listed re-entrant
locking, from Clang's thread safety analysis and gVisor's `checklocks`: a
method calls another method that locks the same mutex while still holding
it, which deadlocks because Go's mutexes are not re-entrant. A crude
prototype that matched any lock anywhere in the caller found 150 hits, and
every sampled one had released the lock before the call, so the survey left
the candidate out. The prototype was the problem, not the shape: a rule that
models which locks are held at the call is sound. This record admits
`reentrant-lock`.

## Existing Coverage

- `lock-order-inversion` follows the same held-lock state and reports two
  different mutexes taken in opposite orders. It skips a pair of the same
  mutex, which is this rule's case, and follows calls one level deep.
- `lock-held-across-blocking-call` reports blocking operations under a lock,
  not a second acquisition of the same lock.
- `lock-not-released`, `deferred-lock`, `unlock-without-lock` and the policy
  rule `lifecycle/lock-across-call` cover missing or misplaced unlocks and
  calls across a boundary, not re-entry.
- `go vet` and Staticcheck have no re-entrant lock check.

## Contract

The rule follows the locks each function holds with the walker
`lock-order-inversion` uses: Lock and RLock hold a `sync.Mutex` or
`sync.RWMutex`, a call to Unlock or RUnlock that is not deferred releases
it, a branch that returns, panics, breaks, continues or jumps restores the
set held before it, after an `if` statement only the mutexes held on every
branch that falls out of it stay held, function literals are walked on their
own, and a call started by a `go` statement does not run under the caller's
locks. A mutex is identified by its chain of struct fields from the variable
it is reached through, as in `c.inner.mu`, or by the package variable that
is the mutex.

While a mutex is held it reports:

- a second Lock or RLock of the same mutex reached through the same
  variable;
- a direct call of a function or method of the package that locks that
  mutex itself or through further direct calls of the package, computed to a
  fixed point, when the call's receiver is the same variable, or a field of
  it that leads to the mutex, or when the mutex is a package variable.

A callee that unlocks the caller's mutex in a statement of its own before it
locks it, as in an unlock-and-relock helper, is not reported; this is the
release rule `lock-order-inversion` uses. Two RLock calls are reported too,
because the `sync` documentation prohibits recursive read locking: a writer
that waits between them blocks the second one. The message names the held
mutex, the function holding it and the callee, and two related spans point
at the held Lock and at the callee's Lock when they are in the same file.

Positives with fixtures: a direct callee, a transitive callee, a second Lock
in one function, a recursive read lock through a call and in one function, a
lock whose else branch returns, an embedded mutex, a field receiver, a
method promoted from an embedded struct and from an embedded pointer, a
package mutex, and a call from another file. Near misses with fixtures: a
call after the unlock, an unlock in an early-return branch, locks in two
exclusive `if` branches each with a deferred unlock, another instance's
method, a different mutex, `go` statements and function literals,
unlock-and-relock helpers in plain statements and in switch and select
clauses, two instances of one type, recursion and call cycles without locks,
a method expression, a receiver returned by a call, and a receiver of a
non-struct type.

Known limitations: a mutex reached through two variables is two mutexes to
the rule, and a variable reassigned while the lock is held, as in
`c.mu.Lock(); c = other; c.Len()`, is still treated as the value that was
locked, so that call is reported although `other` holds a different mutex.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase first reported one finding, in
an application test: an HTTP handler literal locks a mutex with a deferred
unlock in an `if` for one request path and again in a later `if` for
another. The paths are exclusive, so the code is correct; the walker had
kept the first branch's lock held after the `if`. The rule now keeps a
mutex held after an `if` only when every branch that falls out of it holds
it, and the fixtures pin that case. The full rerun reports no findings in
applications A–D or golib. go-passkey did not load because of a type error
in its own tests.

## Presets

Suspicious. Every reported shape deadlocks on the path it describes: the
goroutine waits for a mutex it holds itself, or for a read lock that a
waiting writer blocks. The hit run has no remaining finding and its one
false positive was removed by the narrowing above.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types and analyzes each package once. It supports Go 1.25
and later and honors ordinary suppressions.

## Fix

No fix is offered: the right repair is an unexported variant that expects
the lock held, or a narrower critical section, and that is a design choice.

## Compatibility

The rule is new. It adds a rule to the suspicious preset, so profiles that
include suspicious gain it, which is a minor change.
