# Math Rand Use Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for insecure randomness: `math/rand` values used where
they must be unguessable. gosec reports every `math/rand` use as G404. The
suspicious rule `math-rand-token` (see its
[record](math-rand-token-rule-admission-2026-12-05.md)) covers the narrow
case of characters picked for a token. This record admits gosec's broad
contract as an opt-in rule, so a codebase can require `crypto/rand` by
default and review each `math/rand` call.

## Contract

`math-rand-use` reports every call of a `math/rand` or `math/rand/v2`
package function or of a method declared in those packages, such as
`(*rand.Rand).IntN`, outside test files. The finding is on the called
function. A method value taken without a call, `crypto/rand`, and test files
are not reported; each has a fixture.

## Why Restriction

Jitter, load spreading, sampling, and shuffling are the right use of
`math/rand`, and a call does not say which use it serves. Reporting every
call is a policy that a codebase chooses, so the rule is enabled only by
exact ID.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported 23 findings, none in the
applications:

| Where | Count | Classification |
| --- | ---: | --- |
| `go-concurrency-limit` benchmark report | 14 | simulated load for a benchmark |
| `go-retry` | 3 | retry jitter |
| `go-authentication` jwt and oidc key refresh | 2 | refresh jitter |
| `go-adaptive-throttle`, `go-circuit-breaker` | 2 | probabilistic admission |
| `go-cache` | 1 | expiry spread |
| `go-transactional-outbox` relay | 1 | backoff jitter |

None needs an unguessable value, which is why the rule is opt-in.

## Preset

`restriction`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the callee. It visits calls, skips test files,
generated files, and packages with type errors, supports Go 1.25 and later,
and honors ordinary suppressions.

## Fix

None. `crypto/rand` has a different API and cost.

## Compatibility

New opt-in rule; no profile or default-reachable preset includes it.
