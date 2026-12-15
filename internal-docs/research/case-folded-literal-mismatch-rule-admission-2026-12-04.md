# Case-Folded Literal Mismatch Rule Admission, 2026-12-04

## Defect

A comparison against a case-folded value can be unmatchable:

```go
switch strings.ToLower(method) {
case "GET":
	return read()
}
```

`strings.ToLower` never returns an ASCII uppercase letter, so the `"GET"` case
is dead and `GET` requests fall through unhandled. The same holds for
`strings.ToLower(x) == "Head"`, and for `strings.ToUpper` against a constant
with an ASCII lowercase letter. This is the Go form of clippy's
`match_str_case_mismatch` (correctness), whose or-pattern extension (#17759) was
recorded in the [clippy catch-up review](clippy-catch-up-2026-12-03.md).

## Existing Coverage

The compiler accepts the comparison. `go vet` and Staticcheck do not report
it; Staticcheck SA6005 only flags comparisons that fold both operands, such as
`strings.ToLower(a) == strings.ToLower(b)`, and never inspects constant
operands or switch cases. No Glippy rule covers it.

## Contract

The rule reports a constant string, at its source range, when:

- it is a case expression in a `switch` whose tag is a direct `strings.ToLower`
  or `strings.ToUpper` call, or one operand of `==` or `!=` whose other operand
  is such a call; and
- it contains an ASCII letter the folding function never produces: an
  uppercase `A` to `Z` for `ToLower`, or a lowercase `a` to `z` for `ToUpper`.

Only ASCII letters decide the mismatch. `strings.ToLower` maps every ASCII
uppercase letter and leaves other ASCII bytes alone, and no Unicode lowercase
mapping produces an ASCII uppercase letter; the same holds in reverse for
`ToUpper`. Non-ASCII letters are ignored because some cased letters, such as ϒ
(U+03D2) or ß, have no simple case mapping and survive the folding call
unchanged, so `strings.ToLower(x) == "ϒ"` can be true. Named constants and constant conversions count, because the
value, not the spelling, decides the comparison.

## Near Misses

These do not report, and each has a fixture: matching-case constants, empty
strings, digits and punctuation, non-ASCII letters of either case, variables
and package variables, `strings.TrimSpace` and other functions, tagless
switches, look-alike methods and local functions, a local variable that shadows the
`strings` package, concatenations of the folded
result, ordering comparisons, `bytes.ToLower`, `strings.ToTitle`,
`strings.EqualFold`, `unicode.ToLower`, and a folded value stored in a variable
before comparison.

## False-Positive Boundary

A report is a proven dead comparison, so a false positive would need a
`strings.ToLower` result that contains an ASCII uppercase letter, which the
standard library does not produce. A deliberately dead comparison, for example
in a compatibility test, needs a reasoned suppression.

## Preset

The defect is incorrect behavior, but adding a rule to the default
`correctness` preset is an adoption-affecting change under the
[compatibility policy](../../docs/compatibility-policy.md). The rule is admitted to
the opt-in `suspicious` preset with the correctness category. Promotion to the
default preset is a separate change that needs the release-note and noise
evidence the policy requires.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the `strings` functions and constant values.
It visits switch statements and binary expressions, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

No fix is offered. Whether the literal, the folding function, or the
comparison is wrong is a program decision.

## Frequency, Cost, And Dogfood

The catch-up prototype found 80 case-folded switches and 6 case-folded
comparisons over the external application codebase and the reusable `go-*`
modules, with no mismatched constant. Running the implemented rule on
applications A and B, `go-openapi`, and `go-http-client` reported nothing. The
rule is preventive: it has no current hits in our code and cannot produce a
false positive within its contract.

Each visited node does constant work plus one pass over the constant's bytes,
with no extra package loading. The focused benchmark is
`BenchmarkCaseFoldedLiteralMismatchPackageAnalysis`.

## Compatibility

This is a new opt-in rule in the suspicious preset and does not change the
default preset or any existing rule, so it is a minor change.

## Promotion To Correctness, 2026-12-12

DEVELOP-6724 gathers the noise evidence this record asks for. A
read-only run on 2026-12-12 over 248 Golib modules, seven of which did
not load, and nine private application modules reports nothing, so the
rule has no false positive in the corpus, and its fixtures pin the
shapes it leaves alone. On go-identity, a default-profile run without
the cache took 3.0 seconds before the promotion and 2.7 seconds after,
and 1.0 second warm in both, so the added rules cost nothing measurable.

The rule now belongs to both `correctness` and `suspicious`, so
configurations that select only `suspicious` keep it. The release notes
of the next minor release must announce it as an adoption-affecting
change: projects on the `default` and `recommended` profiles see its
findings for the first time and can allow it with
`-A case-folded-literal-mismatch` while they fix them. The roadmap lists
it under Pending Adoption-Affecting Changes.
