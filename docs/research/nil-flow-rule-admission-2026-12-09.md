# Nil Flow Rule Admission, 2026-12-09

## Defect

A value that may be nil reaches an operation that panics on nil:

```go
target, _ := url.Parse(raw)
return target.Host // url.Parse returns a nil *URL with its error
```

```go
client, ok := clients[name]
if !ok {
	log.Printf("unknown client %q", name) // falls through with a nil client
}
return client.Do(request)
```

A plain map read without comma-ok, such as `clients[name].Do(request)`, is
reported only with the `map-reads` option; divergence N34 records why.

The nil comes from a nil literal, a map read, a failed type assertion, a
result used after its error was discarded or not checked, or a function whose
summary says it may return nil. The panic is a dereference, a field access, a
method call through an interface or a value-receiver method through a
pointer, a write into a map, or an argument to a parameter the callee
dereferences.

## Existing Coverage

The compiler and `go vet` report none of these. Glippy's `nilness` and
`nil-map-write` report only values proven nil on every path, so a value that
is nil on one path, or nil because of what a callee returns, is not reported.
NilAway reports these classes, and the [engine design
note](nilability-engine-design-2026-12-08.md) records why glippy builds its
own analysis instead of running NilAway.

## Contract

The rule reports each sink the nilability engine lists for a function, as
`Consumer API` in the design note describes, at the operation that panics.
Its message key is the operation's class from `internal/nilability/class.go`,
so the NilAway parity scoreboard matches findings to NilAway's expectations
by line and class. An argument to a demanded parameter takes the class of the
most specific operation the callee performs with it. A load the compiler
inserted to call a value-receiver method through a pointer has no position;
the rule reports it at the call, as a method call, and one inserted for a
method value at the method value. A range over a function calls it at the
range expression. A sink with no position and none of these shapes is not
reported.

The rule leaves a dereference of a value proven nil to `nilness`: it skips a
sink where `nilness` reports a dereference, including through its error-return
relationships. The two rules report the same panic once when both are
enabled, and nil-flow alone does not report a dereference that `nilness`
reports.

Positive and nearby negative cases are in `internal/rules/nil_flow_test.go`,
and the parity scoreboard in `internal/nilability/parity` scores the rule
with `nilness`, and with `map-reads` on, against NilAway's fixtures. Deliberate differences from NilAway
are rows in [nilability-divergences.md](nilability-divergences.md).

## False Positives

The design note's budget applies: at most 0.02 per thousand non-test lines on
the large private application modules and 0.1 per thousand lines on a
hand-classified corpus sample, before the rule leaves the nursery. The rule
starts in the nursery until the phase 1 categories reach parity and those
rates are measured.

## Tier, Policies And Fixes

The rule needs SSA, effect facts and nilability facts. Generated files and
packages with type errors are skipped, and glippy's normal suppression
directive applies on the reported line. No fix is offered, because what to
do with a nil value is a program decision.

## Cost

The engine's cost is measured in DEVELOP-6969: on a large private
application module the engine adds about 15 % warm wall time and 17 % peak
memory, over the budget of 10 % and 5 %. That gap must close before the rule
leaves the nursery. The rule itself adds a `nilness` run per function that
has a sink. On NilAway's fixtures, 1,206 expectations over 32
categories, it reports 719 findings together with `nilness`, of which 403
match an expectation; the frequency on real code is measured with the
false-positive rate above.
