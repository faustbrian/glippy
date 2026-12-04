# String Rune Truncation Rule Admission, 2026-12-04

## Defect

Slicing a string indexes bytes, not characters:

```go
if len(name) > maxName {
	name = name[:maxName]
}
```

When byte `maxName` falls inside a multi-byte UTF-8 sequence, the result ends
in half a character. JSON encoders replace the broken byte with U+FFFD, so a
label or message shows "�"; Prometheus label values, PostgreSQL text, and
strict partner APIs reject it. This is the Go form of clippy's `string_slice`,
which ranks eleventh in the [strict rules survey](strict-rules-survey-2026-12-03.md).

## Existing Coverage

The compiler, `go vet`, Staticcheck, and the application lint floor accept
the slice. `gosec` G115 covers integer conversions, not string slicing. No
Glippy rule inspects truncation bounds.

## Contract

The rule reports a slice of a non-constant string `s` that cuts it to a byte
length `n` proven smaller than `len(s)`:

- `s[:n]`, `s[0:n]`, or `s[len(s)-n:]` inside `if len(s) > n` or
  `if len(s) >= n`, including either side of the comparison and conjuncts of
  `&&`;
- the same slices after `if len(s) <= n` or `if len(s) < n`, including
  disjuncts of `||`, whose body ends in a return, a branch, or a panic; and
- `s[:min(n, len(s))]` with either argument order.

The bound must match by constant value, variable or field path, or the same
side-effect-free arithmetic over those. Scanning stops at the first
assignment to the string or the bound after the guard.

These shapes are not reported, because they show the cut is safe or repaired:
a body or following statements that use `unicode/utf8` or
`strings.ToValidUTF8`; an if initializer that assigns a `strings` or `bytes`
index result; a condition that checks `s[n]` is an ASCII byte; and a slice
that is only compared, as an operand of `==` or `!=` or an argument of
`strings.EqualFold`, `HasPrefix`, or `HasSuffix`, where a split character only
makes the comparison false.

## Near Misses

These do not report, and each has a fixture: byte slices and three-index
slices; unguarded slices; a different bound or string; slices in the short
branch, the else branch, or after a guard whose body falls through; repairs
with `utf8.ValidString`, `strings.ToValidUTF8`, or `utf8.RuneError`; bounds
from `strings.IndexByte`; zero bounds; constant strings; a reassigned bound;
slices inside function literals; nonzero low bounds; `min` without `len(s)`
or with `len(s)` twice; bounds that are calls; a `min` cut validated with
`utf8.ValidString`; compared-only cuts; and an ASCII byte check at the bound.

## False-Positive Boundary

The rule cannot know which strings hold only ASCII. Dates, hexadecimal
digests, routing codes, and constant English messages are reported even though
their cuts are safe, and a cut that the next statements validate byte by byte
is reported too. Those need a reasoned suppression or a rune-boundary cut,
which costs nothing for ASCII input. That noise is why the rule is admitted to
the `nursery` preset.

## Preset

The rule joins the opt-in `nursery` preset with the correctness and suspicious
categories, as the roadmap requires when false positives are uncertain.
Promotion needs a lower false-positive share than the dogfood below shows.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to recognize strings, the `len` and `min` builtins,
constants, and the `strings`, `bytes`, and `unicode/utf8` packages. It visits
statement lists in blocks and case and select clauses, skips generated files
and packages with type errors, supports Go 1.25 and later, and honors
ordinary suppressions.

## Fix

No fix is offered. Whether the limit counts bytes or characters is a program
decision, and a rune-boundary cut changes non-ASCII output.

## Frequency, Cost, And Dogfood

Over the private application monorepo's applications and the reusable `go-*`
modules, the rule reports 11 production and 16 test sites. Of the production
sites, two are true positives filed as defects: the ship application's GLS
adapter cuts names, street lines, and cities to 40 bytes (DEVELOP-6511), and
`go-http-middleware` cuts request-controlled observation values
(DEVELOP-6512). One, a PostgreSQL identifier prefix in `go-tenancy`, is
recorded as a suspicion on DEVELOP-6419. The other eight are safe: two dates,
a routing code, a hexadecimal hash, two constant ASCII messages, and two time
zone suffixes validated byte by byte right after the cut. The test sites
truncate fixture output for failure messages. The compared-only, ASCII byte,
and `utf8` exclusions came from this run and removed four false positives.

Each statement list costs one pass per `if` statement over the guarded
statements, with no extra package loading. The focused benchmark is
`BenchmarkStringRuneTruncationPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the nursery preset and does not change the
default preset or any existing rule, so it is a minor change.
