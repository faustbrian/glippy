# Glippy Unreleased Changes

Status: draft notes for the next release

## Sentinel Checks Through Named Results

`nil-flow` now reads a result declared or inferred non-nil beside a
sentinel error past `errors.Is(err, Sentinel)` or `err == Sentinel` also
when the error is a named result of a function with a deferred call,
which Go keeps in memory, so such callers are no longer reported.
