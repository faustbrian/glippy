# Uncancellable Send Rule Rejection, 2026-12-05

## Candidate

DEVELOP-6611 proposed reporting, in a function with a `context.Context`
parameter, a channel send outside a select that also waits on
`ctx.Done()`, on the grounds that the send blocks forever once the receiver
is gone and the function then ignores cancellation.

## Prototype

The prototype reported a plain send statement, and a select whose cases
were all sends and that had no default, in any function declaration or
literal with a context parameter. It skipped sends on a local channel made
in the same function with a non-zero buffer, since a result channel sized
for its senders cannot block. A goroutine literal that only captured the
context was checked against its own parameters, which kept it apart from
`abandoned-unbuffered-send`.

## Evidence

A read-only run over every module under the application monorepo's `apps`
and every local `go-*` checkout reported 258 sends: 234 in tests and 24 in
production code. Each production finding is a send that cannot block:

- **Buffered result channels:** most send on `done`, `failure` or result
  channels that callers create with a buffer of one per sender, for example in
  `go-http-client/pool.go` and in application A's `doogaltask` and
  `providerexecution` renewal loops.
- **Drained job channels:** some feed a local job channel that worker goroutines
  range over until it is closed, as in application B's search handler.

The test findings are fakes and harnesses that signal progress on channels
the test always drains.

## Decision

The candidate is rejected, because it can't be implemented soundly with the
facts Glippy has. A send is a defect only when it can block forever, and
that depends on the channel's capacity where it is made and on whether every
receiver keeps receiving. Both usually live in another function, often in a
caller. Without interprocedural capacity and receiver-lifetime facts, the
check reports sends that cannot block, and such a report isn't wrong code.

It is not admitted to `restriction` either. A restriction rule enforces a
convention that prevents a real defect class, but "every send selects on
cancellation" has no defect behind it when the send can't block. It would
be a convention without a defect to prevent.

`abandoned-unbuffered-send` keeps covering the shape that can be proven: a
goroutine that sends on a local unbuffered result channel the parent may
abandon. The loop half of the same candidate is admitted as
`uncancellable-loop`.

## Reconsider When

A production leak from a blocked send is found, or Glippy gains channel
capacity facts across calls that can show a parameter channel is
unbuffered.
