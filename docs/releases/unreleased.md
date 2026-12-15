# Glippy Unreleased Changes

Status: draft notes for the next release

## Contracts On Interface Methods

A project contract can now name a method an interface declares, such as
`example.com/project/store.Store.Get`, and calls through that interface
honor its `noreturn`, `returns` and nilability fields other than
`nil-error` and `writes-nothing`. A contract that states `must-use`,
`closes`, `takes-ownership`, `completes-transaction`,
`invokes-cancellation`, `blocking`, `nil-error`, `writes-nothing` or
`returns-alias` on an interface method, or
names the method through an embedding interface or a type defined from
the declaring one, now fails with an error that names the declaring
interface. `returns = true` still leaves the `testing` failure and skip
methods never returning, also through `testing.TB`. The native effect
cache component moves to `native-effects-v79`, so earlier cache entries
miss once and are rebuilt.

## Idempotent Mutation Skips Reads And Dispatcher Mounts

`resilience/idempotent-mutation` no longer reports a go-jsonrpc method
whose constant name declares a read: its operation, after the last `.`
or `/`, starts with get, list, query, search, find, fetch, lookup,
retrieve, read, count, describe, show or suggest and has no later `or`
or `and` word, such as `list_orders` or `orders.get`. It also no longer
reports a mutating HTTP route, or go-router route `Handler`, that mounts
a go-jsonrpc `HTTPHandler`, because the dispatcher's methods are checked
where they are registered in a governed package. A read-named method
that writes is trusted as a read and is no longer reported.

## Sentinel Checks Through Named Results

`nil-flow` now reads a result declared or inferred non-nil beside a
sentinel error past `errors.Is(err, Sentinel)` or `err == Sentinel` also
when the error is a named result of a function with a deferred call,
which Go keeps in memory, so such callers are no longer reported.

## Unobserved Zero Values In Constructor-Only

`domain/constructor-only` no longer reports a zero `var` declaration of a
governed type whose first mention after the declaration assigns it without
reading it, as in `var a money.Amount` followed by `a, err := money.Parse(s)`.
That first mention may also be an `if` with an `else`, or a `switch` or type
switch with a `default`, when every branch assigns the variable first and no
`goto` or `break` can skip the assignment. A variable assigned only inside a
loop, an `if` without an `else` or a `switch` without a `default` is still
reported, because its zero value can escape. A zero value returned beside the
constant `false` in any position, as in `return money.Amount{}, false, nil`,
now counts as a failure path like a trailing `false`, unless another result is
the constant `true`.

## Test-Only Helpers In A Single External Test File

Linting one external test file, as an editor does, now reads what the
package's in-package test files declare as a run over the whole package
does. After a call to a helper declared only in `export_test.go` that
never returns, `nilness` no longer reports a dereference, and
`discarded-pure-result` now reports a discarded result of such a helper
with no side effects, or of a function in the external test that only
calls one. The native effect cache component moves to
`native-effects-v79`, so earlier cache entries miss once and are
rebuilt.
