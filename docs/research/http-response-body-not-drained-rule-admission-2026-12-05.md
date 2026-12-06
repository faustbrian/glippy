# HTTP Response Body Not Drained Rule Rejection, 2026-12-05

## Candidate

DEVELOP-6628 proposed a rule for an `*http.Response` whose body is closed on a
path where it was never read to EOF, for example on an early return after a
bad status, without `io.Copy(io.Discard, resp.Body)` first. The premise was
that the transport then cannot reuse the connection, so under load every such
request opens a new TCP and TLS connection.

## Decision

Rejected: the rule would report code that is not wrong. In the Go versions we
support, closing an unread body does not cost the connection in the cases
the rule could find.

- HTTP/1. `net/http` drains an unread body on `Close` itself: when the
  response's `ContentLength` is at most `maxPostCloseReadBytes`, 256 KiB, the
  transport reads up to that many bytes, for at most
  `maxPostCloseReadTime`, 50 ms, and puts the connection back in the idle
  pool if it reaches the end. Go 1.27.4's `transport.go` has the constants
  and `maybeDrainBody`. A manual `io.Copy(io.Discard, ...)` before `Close`
  adds nothing for small bodies, and for large ones draining by hand costs
  more than a new connection.
- HTTP/2. Closing an unread body resets only that stream; the connection
  stays open and keeps serving other streams.
- `HEAD` responses and `204` and `304` statuses have no body, so there is
  nothing to drain.

## Evidence

The prototype found 15 reports in the application monorepo and golib, all
bodies closed unread on deliberate rejection paths: oversized headers, bad
media types, unsupported encodings, unexpected statuses, and a readiness
probe that checks only the status. Under the drain-on-close behavior above,
none of them loses its connection for a small error body, and none should
read a large untrusted body just to keep the connection.

## Outcome

No rule is added. `http-response-body-not-closed` still reports bodies that
are never closed, which does leak the connection.
