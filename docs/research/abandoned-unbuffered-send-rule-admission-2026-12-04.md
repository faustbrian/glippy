# Abandoned Unbuffered Send Rule Admission, 2026-12-04

## Defect

A goroutine that delivers its result on an unbuffered channel blocks until
someone receives:

```go
result := make(chan int)
go func() { result <- compute() }()
select {
case value := <-result:
	return value, nil
case <-ctx.Done():
	return 0, ctx.Err()
}
```

When the context ends first, the parent returns and nobody receives. The
goroutine blocks on its send forever and leaks, with everything it
references. A buffer of one lets the send complete. goleak reports this class
at run time, and it ranks sixth in the
[strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, and Staticcheck accept it. Glippy's channel rules
cover use after close and busy selects, and the policy goroutine rules cover
where goroutines start, not whether their sends can complete.

## Contract

The rule reports the `make` call of a local channel when:

- it is defined with `make(chan T)` or `make(chan T, 0)`;
- a function literal started by a `go` statement in the same function sends on
  it with a plain send statement, outside any `select`;
- every other use of the channel in the function is a receive in a `select`
  case of the parent function, and at least one such `select` has a default
  or another communication case whose body returns or panics, so the parent
  can leave without receiving.

Any other use, such as a plain receive, a range, a close, passing the channel
to a function, storing it, or capturing it in a literal that is not launched,
means the receive may be guaranteed and suppresses the report. The
diagnostic relates the first send.

## Near Misses

These do not report, and each has a fixture: a buffered channel; a plain
receive; a send that selects on the same cancellation; a select in a loop
whose other case continues; a receive after the select drains the channel;
passing the channel on; a deferred close in the goroutine; a sending literal
that is not launched; a select whose only case receives; and a run-time
buffer size. Positive fixtures cover a context case, a timer case that
panics, a default case, a `var` declaration with an explicit zero size, and
several sends in one goroutine.

## False-Positive Boundary

A report is a goroutine that blocks forever whenever the parent leaves
through the other case. A false positive needs that case to be unreachable in
practice, or a process that exits right after; both need a reasoned
suppression, and the buffer of one costs nothing.

## Preset

The defect is a goroutine leak, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `make` and local variables. Source structure
within one function is enough for its contract, so it does not request a
CFG. It visits function declarations and literals, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. A buffer size or a cancellable send is a program decision.

## Frequency, Cost, And Dogfood

The survey prototype matched one test site and no production code with a
syntactic matcher. Running the implemented rule over every module of the
private application monorepo's applications and the reusable `go-*` modules
reported nothing, because the contract also requires an escape case that
leaves the function and no other use of the channel. The rule is preventive.

Each function costs one walk to find unbuffered channels and, only when one
exists, three more walks over its body. The focused benchmark is
`BenchmarkAbandonedUnbufferedSendPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.
