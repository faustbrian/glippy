# HTTP Response Body Not Drained Rule Admission, 2026-12-06

This record replaces the 2026-12-05 rejection, which rested on a premise
that holds only from Go 1.27.

## Defect

Before Go 1.27, the HTTP/1 transport reuses a connection only when the
previous response body was read to the end before it was closed. Closing
a body that was never read, typically on an early return after a bad
status, makes the transport discard the connection, so under load every
such request opens a new TCP and TLS connection. The candidate came from
DEVELOP-6628 under DEVELOP-6600.

## Sources

`net/http/transport.go` in the Go 1.25.0 and 1.26.0 toolchains:
`bodyEOFSignal.Close`
calls `earlyCloseFn` when the body has not reached `io.EOF`, and the
`earlyCloseFn` that `persistConn.readLoop` installs sends `false` on
`waitForBodyRead`, which closes the connection instead of returning it to
the idle pool. Neither file has `maxPostCloseReadBytes` or
`maybeDrainBody`. Go 1.27.4's `transport.go` adds both: `Close` reads up to
256 KiB for at most 50 ms and keeps the connection when it reaches the
end. The 2026-12-05 record cited only the Go 1.27.4 source and so
rejected a defect that every module still declaring an older go version
has.

## Existing Coverage

`http-response-body-not-closed` reports bodies that are never closed,
which leaks the connection on every Go version. Nothing reports bodies
closed unread.

## Contract

The rule runs only for modules whose go version is before 1.27, through
the new `MaximumGoVersion` metadata, the counterpart of
`MinimumGoVersion`: a rule with it is skipped when the module's go
version is at or after the maximum, or unknown. Outside test files, it
follows an `*http.Response` from a call that returns it with an error,
checked by a returning `err != nil` guard, and reports an explicit
`Body.Close`, or a return that runs a deferred `Body.Close` or a deferred
function literal that calls it, on a path where the body has not been
read, drained or handed to another function; a nil check of the body
is not a read. Responses from
`http.Head` and `Client.Head` have no body and are skipped.

## Near Misses

Each has a fixture: a body drained with `io.Copy(io.Discard, ...)` before
an error return, a deferred drain helper, a response handed to a helper,
a body read with `io.ReadAll` before `Close`, a nil-body check, a switch
on the response, a reassigned response variable, responses from
`Client.Head` and `http.Head`, and test files. The same unread body in a
module declaring go 1.27 or later is not reported.

Positives: a deferred `Close` with error returns, an explicit `Close` on
the 204 path, a deferred function literal that closes the body, a
deferred `Close` registered on one branch only, a `Close` inside another
call's arguments with a later read in a function literal, a `Close` after
a read on one branch only, in a loop and in an `if`, and a deferred
`Close` before returning only the status, for modules declaring go 1.25
and 1.26.

## False-Positive Boundary

A 204 or 304 response has no body, but the rule does not look at the
status, so closing it unread is reported. HTTP/2 responses reset only
their stream on `Close`; the rule cannot tell which protocol a response
used. A module that builds with Go 1.27 or later but still declares an
older go version is reported although its toolchain drains on `Close`.

## Frequency And Dogfood

A read-only run on 2026-12-06 over every module in the monorepo and golib
at any depth, 268 modules including Glippy, reported 6 sites, all in the
25 modules that still declare go 1.26; the other 243 declare 1.27 or
later and are skipped. None is a defect:

- five returns in the shutdown measurement of
  `go-service/benchmarks/platform/cmd/measure/main.go`, a one-shot
  benchmark command whose single request needs no reused connection;
- the error-status return of the resource sampler in
  `go-service/integration/reference-platform/cmd/platform-load/main.go`,
  which costs a connection only when the endpoint fails.

The 2026-12-05 prototype found 15 sites in the same code base, all bodies
closed unread on deliberate rejection paths, in modules that now declare
go 1.27.

## Preset

Closing an unread body is correct, only slower, and an error path that
runs rarely does not need the connection, so under the rule admission
policy the rule joins the opt-in `restriction` preset for services whose
hot paths must keep their connections.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the control-flow graph. It skips generated files, test
files and packages with type errors, supports Go 1.25 and 1.26 through
`MinimumGoVersion` 1.25 and `MaximumGoVersion` 1.27, and honors ordinary
suppressions.

## Fix

None. How much of a body to drain, and whether to drain it at all, depends
on the expected size and how often the path runs.
