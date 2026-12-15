# Glippy Unreleased Changes

Status: draft notes for the next release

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
