# Math Rand Token Rule Admission, 2026-12-05

## Defect

`math/rand` and `math/rand/v2` are not cryptographic generators. Their
output can be predicted from earlier values or a guessed seed, so a token,
password, or identifier built from them can be guessed. gosec reports every
`math/rand` import or call as G404. Part of DEVELOP-6609.

## Existing Coverage

`invalid-random-bound` checks the bounds passed to `math/rand`, not what the
numbers are used for. `deprecated-identifier-use` reports the package
function `math/rand.Read`, because it is deprecated. Nothing reports the
method `(*math/rand.Rand).Read` or `math/rand/v2`'s `(*ChaCha8).Read`, which
also fill byte slices; this rule does not cover them either, and the gap is
listed in its limitations. `ChaCha8` is a cryptographically strong
generator, but its output is fixed by its seed, so a predictable seed makes
it as guessable as any other.

## Choosing The Signal

The ticket offered dataflow to named sinks or a package-scope policy. A
package-scope policy reports jitter and sampling, which are the right use of
`math/rand`: every production use in our code is one of those. Named sinks
would need a list of token types or variable names. The common way to build
a token, however, has a fixed shape:

```go
out[i] = letters[rand.Intn(len(letters))]
```

Picking a character from a string or a byte or rune slice is how tokens,
passwords, and readable identifiers are assembled, and nothing else in a
service indexes characters at random. The rule reports that shape.

## Contract

The rule reports an index expression whose indexed value is a string, or a
slice or array of bytes or runes, and whose index is a direct call of a
`math/rand` or `math/rand/v2` function or `Rand` method that returns an
integer. The call may be converted, as in `int(rand.Uint32N(4))`, or taken
modulo a length, as in `rand.Int()%len(letters)`. Generic `rand.N` is
covered. The finding is on the index expression.

## Near Misses

Each has a fixture: picking from a slice of other values, such as servers;
jitter durations; a random number stored in a variable before indexing;
indexing with a `crypto/rand` value; a map indexed with a random key; and
test files, which often build random fixture strings.

## False-Positive Boundary

A random character picked for something that need not be unguessable, such
as a display color code, is reported and needs a suppression. A token built
from a random number stored first in a variable, or from `rand.Int63()`
encoded with `strconv`, is not seen.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The production
`math/rand` uses there are retry and circuit-breaker jitter, cache expiry
spread, relay backoff, and a benchmark report. The rule is preventive.

## Frequency, Cost, And Dogfood

The run covered Glippy itself, which is one of the golib modules, and
reported nothing there. Eight golib modules did not load because their
local dependencies are out of step, so they were not checked: `go-identity/apikey/postgres`, `go-identity/http/scim`,
`go-identity/http/session`, `go-identity/oauth`, `go-identity/reference`,
`go-identity/risk/postgres`, `go-library-tools/release/compatibility-consumer`,
and `go-passkey`.

Cost probe: on application A, the largest application module, a warm run of
`glippy lint --only=math-rand-token` took 1.2 to 1.6 seconds against 1.4 to 2.3
seconds for `--only=yoda-condition` over the same packages, so the rule's
cost is within run-to-run variation; package loading dominates. The rule looks only at index expressions whose index is a direct call.

## Compiler And Go Vet Boundary

The compiler and `go vet` accept any use of `math/rand`; `go vet` has no
check for predictable randomness on any supported Go version.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the indexed value and the callee. It visits index
expressions, skips test files, generated files, and packages with type
errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None automatic. `crypto/rand.Text`, added in Go 1.24, replaces most
hand-written token generators, but its alphabet and length differ.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
