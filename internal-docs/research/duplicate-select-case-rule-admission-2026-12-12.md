# Duplicate Select Case Rule Admission, 2026-12-12

## Defect

A select statement runs one case whose communication can proceed, and
chooses at random when several can. Two cases written the same are ready
at the same moments:

```go
select {
case <-done:
	return
case <-done: // copied, meant to wait on tick
	flush()
}
```

When `done` is ready, Go picks one of the two bodies at random, so the
program behaves differently from run to run, and the channel the second
case was meant for is never waited on.

gocritic's `dupCase` reports repeated select cases along with repeated
switch cases. `duplicate-switch-case` ports the switch form; this record
covers the select form, filed as DEVELOP-7356 from DEVELOP-6738.

## Existing Coverage

The compiler and `go vet` accept repeated select cases. No Glippy rule
compares them; `duplicate-switch-case` checks expression switches only.

## Contract

The rule reports a communication case of a select statement whose
communication, printed as written, including the variables a receive
assigns, equals an earlier case's, when:

- the channel and any sent value contain no call, channel receive or
  address operation, since a select evaluates every channel and sent value
  once on entry and two evaluations of such an operand can differ;
- the case's body, printed, differs from the earlier case's body.

Each repeated communication is reported once, at its first repetition with
a different body, with the earlier case as the related span.

## Why Identical Bodies Are Not Reported

Repeating a case with the same body is a known way to make a select
favour one channel: with the case listed twice, a ready channel is chosen
about twice as often as another ready channel. That is deliberate, and
the two bodies do the same thing, so the rule leaves it alone.

Deliberate differences from gocritic v0.15.0, which compares every
communication and warns at every repetition:

- a repeat with the same body is not reported, as above;
- a communication whose channel or value contains a call, receive or
  address operation is not compared, which also skips `<-ctx.Done()`
  written twice, since syntax alone cannot tell that `Done` returns the
  same channel each time;
- each repeated communication is reported once, at its first repetition
  with a different body.

The parser accepts any expression in a select case and only the type
checker rejects one that is not a send or receive; such cases are not
compared, so a file being edited never makes the rule fail.

## Near Misses

Each has a fixture: different channels, a receive and a send on the same
channel, a default case, a repeat with the same body, receives that bind
differently named variables, a `=` and a `:=` receive, channels from a
call, sent values from a call, a channel received from a channel, a sent
value received from a channel, a sent address, different index
expressions, cases the type checker rejects (`case v := ch:`, `case ch:`,
`case !a:`), a suppressed repeat and a generated file.

Positive fixtures cover a repeated receive, a repeated send on a field
selection, a repeated receive assigned with `:=`, a two-value receive
with a parenthesized channel, and a communication listed four times,
reported once at the first repeat whose body differs.

## False-Positive Boundary

A reported case waits on the same channel operation as an earlier case,
evaluated once on entry to the select, so whenever one can proceed both
can, and the bodies do different things. A deliberate design would write
one case and choose inside it; the repeat is a copied case or an
accidental race between two behaviours.

## Preset

The rule joins `suspicious`, beside `duplicate-switch-case`: a repeated
communication with a different body is almost always a copied case, but
it is not dead code, so the default preset is not changed.

## Tier, Generated Files, Versions, And Suppressions

The rule is syntax-only and reads only the file it reports on, so it also
runs on files with type errors, where it skips cases that are not sends
or receives. It reuses `duplicate-condition`'s side-effect check. It
skips generated files,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Which channel the copied case was meant for is a
maintainer decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the external
application codebase, apart from two applications under rework, reports
nothing.

## Compatibility

This is a new rule in the `suspicious` preset, which the strict and
pedantic profiles enable; it does not change the default preset or any
existing rule, so it is a minor change.
