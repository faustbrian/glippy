# Broad Interface Parameter Rule Admission, 2026-12-07

## Candidate

Row B43 of the [survey candidate decisions](survey-candidate-decisions-2026-12-07.md),
which the [pedantic catalog audit](pedantic-catalog-audit-2026-08-13.md)
deferred because breadth had no stable definition. This record admits
`broad-interface-parameter` as a restriction rule with a usage-based
definition.

```go
func count(source io.ReadCloser) int {
	data, _ := io.ReadAll(source) // passes it on: not reported
	return len(data)
}

func first(source io.ReadCloser) byte {
	buffer := make([]byte, 1)
	_, _ = source.Read(buffer) // only Read is called: reported
	return buffer[0]
}
```

"The bigger the interface, the weaker the abstraction" ([Go
Proverbs](https://go-proverbs.github.io/)), and [Code Review
Comments](https://go.dev/wiki/CodeReviewComments#interfaces) asks the
consumer to define the interface it needs. A parameter wider than its use
shuts out callers holding a narrower value and forces fakes to implement
methods nothing calls.

## Existing Coverage

None. `api/interface-placement` checks where interfaces are declared, not
how wide a parameter is. The retired `interfacer` linter suggested
narrower interfaces and was dropped because usage alone cannot tell
whether the wider contract is intended, which is why this rule is opt-in.

## Contract

For each named parameter of a function declaration or function literal
with a body, whose type is a named interface type with at least two
methods, the rule collects every use of the parameter in the body,
including in nested function literals. It reports the parameter when every
use is the receiver of a method call and the calls name fewer distinct
methods than the interface declares. Passing the parameter on, assigning,
comparing, converting or asserting it, or using a method value counts as a
use that may need the whole interface and suppresses the finding, as does
an unused parameter.

Interfaces with an unexported method, such as `testing.TB`, are skipped,
because no narrower interface in another package can stand in for them,
and so is `context.Context`, which every caller already holds.

Positives with fixtures: `io.ReadCloser` with only `Read`, a local
interface with calls inside a closure, a blank parameter beside a reported
one, a four-method interface with three called, and a function literal.
Near misses: every method called, passing the parameter on, a type
assertion, a nil comparison beside a call, a method value, an unused
parameter, a one-method interface, `context.Context`, `testing.TB`, a type
parameter constrained by an interface, and a named struct parameter.

## Frequency And Classification

HITS_BROAD

## Presets

The finding is true by its definition, but a wider interface is often a
deliberate contract, so the rule is a restriction rule.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types. It skips generated files, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

None: the narrower interface may not exist yet, and the signature change
affects every caller.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
