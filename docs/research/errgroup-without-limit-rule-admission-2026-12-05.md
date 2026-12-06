# Errgroup Without Limit Rule Admission, 2026-12-05

## Problem

`errgroup.Group.Go` starts a new goroutine for every call unless the group has
a limit. Called once per item of a runtime-sized slice, map or channel, it
starts as many goroutines as there are items, so concurrent requests,
connections and allocations follow the input size. This is the
unlimited-concurrency candidate of DEVELOP-6601 under DEVELOP-6600.

## Existing Coverage

`lifecycle/unbounded-goroutine-fanout` reports loops that launch goroutines
with the `go` statement, accepts `errgroup.Group` with `SetLimit` as the
bound, and documents that it does not recognize launches through
`errgroup.Group.Go`. `static-worker-pool` reports fixed pools and also skips
`errgroup.Group.Go`. No rule reports an errgroup without a limit.

The ticket's second half, one goroutine per incoming request or message, is
the `go` statement in an accept or receive loop. That is exactly what
`lifecycle/unbounded-goroutine-fanout` reports, since an infinite loop or a
range over a channel is runtime-sized, so this record adds no rule for it and
a call site is reported by at most one rule.

## Contract

The rule `errgroup-without-limit` reports a `Go` or `TryGo` call on a
`golang.org/x/sync/errgroup` group declared in the same function, as a
value without an initializer or as `new(errgroup.Group)`, an `errgroup.Group` literal or its
address, or `errgroup.WithContext`, when the call is inside a runtime-sized
loop that encloses the group's declaration from outside, and the function
never calls `SetLimit` on the group.

## Decisions

- Runtime-sized loops are every `for` loop and every `range` except over a
  constant integer, a constant string, an array value, or an array, slice or
  map literal. A three-clause loop is treated as runtime-sized because its
  bound is usually a length.
- Any `SetLimit` call on the group counts, whatever its argument or position;
  the rule does not judge the limit value.
- Groups received as parameters, copied from fields or returned by helpers
  are not checked, because their limit may be set elsewhere.
- A group declared inside the loop is a group per item: its goroutines are
  bounded by what one iteration starts, so it is reported only when a deeper
  loop launches into it.
- `sync.WaitGroup.Go`, added in Go 1.25, also starts a goroutine per call and
  is not covered; a candidate comment on DEVELOP-6601 records it.
- `Go` calls inside nested function literals are not attributed to an outer
  loop.
- Test files are excluded.

## Sources

- `golang.org/x/sync/errgroup` documentation for `Group.Go` and
  `Group.SetLimit`.
- The bounded spawn-per-item guidance in `lifecycle/unbounded-goroutine-fanout`.

## Fixture

`internal/rulecatalog/server_limits_test.go`.

Positives: `Go` in a range over a slice on a `WithContext` group, `TryGo` in a
range over a channel on a `var` group, and `Go` in a constant inner range
nested in a counting loop on a `new` group.

Near misses: a group limited before the loop; ranges over a slice literal, a
constant integer and an array value; a `Go` outside any loop; groups received
as a parameter, stored in a field, copied from a field, declared as a nil
pointer and filled from a field, and returned by a helper; a group declared inside the loop with two `Go` calls per item; a `Go`
inside a nested function literal; and an unlimited loop in a `_test.go` file.

## Fix

No fix is offered. The limit depends on what each goroutine does and what
the downstream service can take, so a value has to be chosen.

## False-Positive Boundary

Every report is a group whose goroutine count follows a runtime-sized loop.
It is not a defect when that loop is small by construction, such as a few
configured endpoints, which is why the rule is opt-in.

## Frequency, Cost, And Dogfood

A read-only run over all 12 modules in the application monorepo and all 256
golib modules, at any depth, found no reports: production code there barely uses errgroup,
and where it does it sets a limit. The rule is preventive.

Eight modules reported load errors in that checkout because of in-progress
cross-module changes. In `go-identity/oauth`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/risk/postgres` and `go-passkey` only
the test package failed, so production code was analyzed.
`go-identity/reference` loads with `GOWORK=off` and reports nothing. `go-identity/apikey/postgres` and
`go-library-tools/release/compatibility-consumer` do not load; neither
builds an HTTP server or an errgroup.

## Preset

The rule joins `restriction`, like the other fan-out bounds. A loop over a
small runtime-sized collection is often fine, so a project that wants every
fan-out bounded opts in.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It visits files, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Compatibility

This is a new rule in the `restriction` preset. No profile enables it, so it
is a minor change.
