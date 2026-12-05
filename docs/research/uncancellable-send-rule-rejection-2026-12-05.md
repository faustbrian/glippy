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
production code. None of the production findings was a leak:

- **Caller-provided result channels:** most were sends on `done`, `failure`
  or result channels passed in as parameters. Their callers make them with
  a buffer of one per sender, for example `go-http-client/pool.go` and
  `postal`'s `doogaltask` and `providerexecution` renewal loops. The send
  cannot block, but the buffer is visible only at the call site.
- **Fixed job channels:** some fed a local job channel that worker
  goroutines range over until it is closed, as in `location`'s search
  handler. The workers never stop early, so every send is received.
- **Tests:** the test findings were fakes and harnesses that signal
  progress on channels the test always drains.

Telling these apart from a real leak needs the channel's capacity at its
creation and whether every receiver keeps receiving. Both are usually in
another function. The cheap syntactic signals, a parameter channel or a
loop, separate none of the 24.

## Decision

The candidate is rejected. At 0 confirmed defects in 258 findings it would
train readers to suppress it, and a precise version needs interprocedural
channel-capacity and receiver-lifetime analysis that costs more than the
defect class has shown. `abandoned-unbuffered-send` keeps covering the
proven shape: a goroutine that sends on a local unbuffered result channel
the parent may abandon. The loop half of the same candidate is admitted as
`uncancellable-loop`.

## Reconsider When

A production leak from a blocked send is found, or Glippy gains channel
capacity facts across calls that can show a parameter channel is
unbuffered.
