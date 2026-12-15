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
- `s[:min(n, len(s))]` with either argument order, anywhere in a statement,
  a case list, or a select communication.

The bound must match by constant value, variable or field path, or the same
arithmetic over those. Scanning stops at the first assignment to the string,
the bound, or any variable either is built from. A nested `if` that
establishes the same guard owns the slices it covers, so each slice is
reported once.

These shapes are not reported, because they show the cut is safe or repaired:
a guarded body or the statements after the guarded `if` that use
`unicode/utf8` or `strings.ToValidUTF8`; an if initializer that assigns a
`strings` or `bytes` index result; a condition that proves `s[n]` is an ASCII
byte, which makes a front cut at `n` safe but not a tail cut; and a slice that
is only compared, as an operand of `==` or `!=`, a switch tag with constant
cases, or an argument of `strings.EqualFold`, `HasPrefix`, or `HasSuffix`,
where a split character only makes the comparison false. A repair in an
enclosing statement list after a nested block is not seen.

## Near Misses

These do not report, and each has a fixture: byte slices and three-index
slices; unguarded slices; a different bound or string; slices in the short
branch, the else branch, or after a guard whose body falls through; repairs
with `utf8.ValidString`, with `strings.ToValidUTF8` after the `if`, or with
`utf8.RuneError`; bounds from `strings.IndexByte`; zero bounds; constant
strings; a reassigned bound, string, bound variable, or parent struct; slices
inside function literals; nonzero low bounds; `min` without `len(s)` or with
`len(s)` twice; bounds that are calls; a `min` cut validated with
`utf8.ValidString`; compared-only cuts in conditions, bodies, and switch tags;
and ASCII byte checks at the bound in both guard forms. Positive fixtures also
cover early returns ending in `panic`, reversed
operands, case and select clauses, and guards repeated in the same and nested
statement lists, which report once.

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

Over the external application codebase's applications and the reusable `go-*`
modules, the rule reports 11 production and 15 test sites. Of the production
sites, two are true positives filed as defects: a carrier adapter in an
application cuts names, street lines, and cities to 40 bytes (DEVELOP-6511), and
`go-http-middleware` cuts request-controlled observation values (DEVELOP-6512).
One, a PostgreSQL identifier prefix in `go-tenancy`, is recorded as a suspicion
on DEVELOP-6419. The other eight are safe: two dates, a routing code, a
hexadecimal hash, two constant ASCII messages, and two time zone suffixes
validated byte by byte right after the cut. The test sites truncate fixture
output for failure messages. The compared-only, ASCII byte, and `utf8`
exclusions came from this run and removed four false positives.

Each `if` statement costs a pass over the statements it guards and over the
statements after it, to look for repairs and repeated guards, so a statement
list with many guards costs time quadratic in its length; real lists are
short. The rule loads no extra packages. The focused benchmark is
`BenchmarkStringRuneTruncationPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the nursery preset and does not change the
default preset or any existing rule, so it is a minor change.

## Promotion Evidence, 2026-12-12

DEVELOP-6724 checks the bar this record sets: a lower false-positive
share than the original dogfood, 8 of 11 production sites. A read-only
run on 2026-12-12 over 248 Golib modules, seven of which did not load,
and nine private application modules reports 36 sites, 25 in test files
and 11 in production code. One production site is the known true
positive in `go-http-middleware` (DEVELOP-6512), and one, a carrier
failure cause in a private application cut to a byte limit, depends on
whether its sanitizer leaves only ASCII. The other nine are safe: the
`go-tenancy` identifier prefix, which `NewRLSPlan` only builds from an
ASCII identifier it has checked, so the suspicion recorded on
DEVELOP-6419 can close; two constant ASCII error messages in
`go-ecma-regexp` and `go-scim`; two validated time zone suffixes in
`go-xsd`; two dates; a routing code; and a hexadecimal hash. At 9 of 11
the share is higher than before, so the rule stays in `nursery`.
