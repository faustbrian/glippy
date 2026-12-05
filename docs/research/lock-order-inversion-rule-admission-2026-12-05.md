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

The rule is a package rule. It identifies a mutex by its `sync.Mutex` or
`sync.RWMutex` struct field, named or embedded, or package variable. It
walks every function and function literal in source order: `Lock` or
`RLock` marks a mutex held and a non-deferred `Unlock` or `RUnlock`
releases it.

It records an edge from every held mutex to each newly locked one, and from
every held mutex to each mutex that a directly called function or method of
the package locks itself. When both A→B and B→A exist in the package, it
reports every site of both edges. The message names the function on the
other side.

## Near Misses

Each has a fixture and does not report:

- two functions that take the same pair in the same order;
- locks taken one after another, with the first released in between;
- two instances of one type locked one after the other, as in a transfer
  between two accounts.

The positive fixture covers named, embedded, read-write and package-level
mutexes and an inversion through a call.

## False-Positive Boundary

An inversion is a deadlock only if both paths can run at the same time.
Code that runs one path only before any goroutine starts, or only under a
third lock, can't deadlock, and needs a reasoned suppression. Branches are
approximated by source order, and calls are followed one level deep.
Because two instances of one type share an identity, the rule can neither
report nor separate an inversion between two values of one type, such as
two accounts locked in argument order.

## Preset

A deadlock is a correctness defect, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the exact `sync` methods, fields, package
variables and callees, and the whole package to compare functions. It skips
generated files and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

No fix is offered. Choosing the order to keep is a design decision.

## Frequency And Dogfood

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported one finding, and Glippy itself
none. The finding is in `go-cache/load_internal_test.go:264`. The test
deliberately holds a flight's mutation lock while calling `Shutdown` with a
short deadline, to prove that shutdown gives up instead of waiting. It is
the opposite order of `startBackgroundLoad` on purpose, so it is intended.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
