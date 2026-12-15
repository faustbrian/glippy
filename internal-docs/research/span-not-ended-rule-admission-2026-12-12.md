# Span Not Ended Rule Admission, 2026-12-12

## Defect

An OpenTelemetry span is recorded and exported only when `End` runs. A
path that returns without ending a span it started loses the span and
its timing, leaves a gap in the trace, and a span processor that tracks
open spans keeps it in memory:

```go
ctx, span := tracer.Start(ctx, "load")
if err := load(ctx); err != nil {
	return err // span never ends
}
span.End()
```

This is golangci-lint's spancheck `end` check, one of the sound checks
DEVELOP-6751 ports.

## Existing Coverage

No compiler, `go vet` or Staticcheck check knows the span lifecycle.
`resource-not-closed` follows values with a `Close` method, and
`pgx-rows-not-closed` and `pgx-conn-not-released` follow pgx resources;
none follows `End`.

## Contract

The rule follows the `go.opentelemetry.io/otel/trace.Span` result of a
method named `Start` whose results are a `context.Context` and a span,
such as `Tracer.Start`, a promoted `Start` or a custom tracer's `Start`,
when it is assigned to a local identifier. It uses the control-flow
obligation that the pgx resource rules use, and reports the span when a
normally returning path reaches neither `End`, with or without options,
nor an ownership hand-off. A deferred `End` covers every path, a path
that panics needs nothing, and returning the span, storing it in a field,
sending it, capturing it in a function literal, taking its `End` method
value or passing it to a call hands it off, since the receiver may end it.
Passing it to a fmt function or as an any-typed argument of a log or
log/slog call only lends it, so the span stays open. A span that `Start`
returns into the blank identifier, or a `Start` call whose results are
dropped, is reported at once, since nothing can end that span.

## Deliberate Differences From spancheck

- spancheck still reports a span passed to a helper; this rule treats the
  call as a hand-off, trading missed leaks in helpers for no false
  reports from helpers that end the span.
- spancheck accepts a deferred closure only when every return path inside
  it calls `End`; this rule accepts any function literal that captures
  the span.
- spancheck matches configured signatures, `Tracer.Start` by default; this
  rule matches any method named `Start` whose results are a context and a
  span.
- spancheck's `RecordError` and `SetStatus` checks are not ported.

## Known Gaps In The Shared Obligation

A span whose address is passed to a call, such as `defer finish(&span,
&err)`, and a span ended by a deferred function declared before `Start`
assigns it are reported, and spans started in a `switch` or `select` case
body or an `if` init statement are not tracked. The pgx rules share these
gaps; DEVELOP-7370 tracks them.

## Near Misses

Each has a fixture: a deferred `End`, a deferred `End` with an option,
`End` on every path, a deferred closure, an `End` method value passed to a
cleanup function, a goroutine that ends the span, a generic tracer whose
span is ended, a returned span, a span passed to a helper, a span stored in
a field, a span from `trace.SpanFromContext`, which the caller does not
own, a `Start` method that returns something other than a span, a
function-typed struct field named `Start`, and a path that panics.

Positive fixtures cover a span ended only after an early return, a span
never ended, a span from a promoted `Start` declared with `var`, a span
only passed to `slog.Info`, a span lost to a second `Start` into the same
variable, a span from a generic tracer, and spans assigned to the blank
identifier, declared into it with `var`, and dropped with the call.

## False-Positive Boundary

The claim is exact within the obligation's limits above: a reported span
has a returning path with no `End` and no hand-off, or was never assigned. Handing off on every call
trades missed leaks in helpers for no false reports from helpers that
end the span.

## Preset

The rule joins `suspicious`, as the gap analysis proposed: a span left
open is almost always a missing `defer`, but tests and fakes sometimes
drop spans on purpose.

## Tier, Generated Files, Versions, And Suppressions

The rule needs the control-flow graph and the shared obligation solver.
It skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

No fix is offered. Adding `defer span.End()` is usually right, but where
the span should end is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over 248 Golib modules and the nine modules of the
external application codebase, apart from two applications under rework,
reports 1 span, in a go-transactional-outbox test fake whose `Start`
deliberately replaces the span it started with nil on one path. About 65
files in the corpus start spans, and the rule finds every other started
span ended or handed off on every path. Seven go-identity and go-passkey modules did not load
because of in-progress work and were not analyzed.

## Compatibility

This is a new rule in the `suspicious` preset. It adds findings for
projects that enable that preset, so it is a minor change with release
notes.
