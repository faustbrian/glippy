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

For each named parameter of a function declaration with a body, whose
type is a named interface type with at least two methods, the rule collects every use of the parameter in the body,
including in nested function literals. It reports the parameter when every
use is the receiver of a method call and the calls name fewer distinct
methods than the interface declares. Passing the parameter on, assigning,
comparing, converting or asserting it, or using a method value counts as a
use that may need the whole interface and suppresses the finding, as does
an unused parameter.

Some functions cannot choose their parameter types, so they are skipped:
function literals, whose type usually comes from where they are passed or
assigned; a function that its package uses as a value rather than only
calling it, such as an HTTP handler registered by name; and a method that
implements a method of an interface declared in its package or a direct
import, such as `ServeHTTP` or `Format`. A function used as a value only
from another package is still reported.

Interfaces with an unexported method, such as `testing.TB`, are skipped,
because no narrower interface in another package can stand in for them,
and so is `context.Context`, which every caller already holds.

Positives with fixtures: `io.ReadCloser` with only `Read`, a local
interface with calls inside a closure, a blank parameter beside a reported
one, a four-method interface with three called, a method that implements
no interface, and generic functions called with explicit type arguments.
Near misses: every method called, passing the parameter on, a type
assertion, a nil comparison beside a call, a method value, an unused
parameter, a one-method interface, `context.Context`, `testing.TB`, a type
parameter constrained by an interface, a named struct parameter, a
function literal, a function used as a value, and a method that implements
a local interface.

## Frequency And Classification

A capped, read-only run over the golib `go-*` modules and applications A–D
of the external application codebase first reported 1,434 findings. Most
were functions whose signature something else fixes: HTTP handlers taking
an `http.ResponseWriter` (356), `Format` methods taking an `fmt.State`
(212) and directory-walk callbacks taking an `fs.DirEntry` (41). Those
would report code that cannot be changed, so the skips above were added,
including methods registered as method values. The final run reports 403
findings, 262 in the applications and 141 in golib, 30 of them in tests.
Most are `pgx.Tx` parameters (187) of functions that call only `Exec`,
`Query` or `QueryRow`, then `hash.Hash` (15), local transaction
interfaces, `pgx.Rows` and cache clients. The
read sample matches the contract: each function could accept a narrower
interface. None is a defect. One golib module did not load because of a
type error in its tests.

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
