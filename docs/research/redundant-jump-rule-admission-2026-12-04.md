# Redundant Jump Rule Admission, 2026-12-04

## Defect

A Go switch case never falls through into the next case, and a function
without results returns when its body ends, so these statements do nothing:

```go
switch kind {
case "a":
	handle()
	break
}

func run() {
	work()
	return
}
```

Both suggest to readers that control would otherwise continue. This is
Staticcheck's S1023, part of the S1 simplification port tracked in
DEVELOP-6524. The [expert guidance survey](go-expert-guidance-2026-12-04.md)
lists the Google style rule against a trailing `break` as covered by S1023.

## Existing Coverage

The compiler and `go vet` accept both statements. gofmt's `-s`
simplification and the modernize adapter do not remove them. Staticcheck
S1023 reports both, and Staticcheck runs through golangci-lint in the
checkout, document, forex, identity, postal, rate and ship applications.
Glippy's `ineffective-break`, in the correctness preset, reports a final
unlabeled break in a case of an expression switch or select written directly
in a loop body, because that break more likely means to leave the loop. No
Glippy rule reports the other trailing breaks or trailing returns.

## Contract

The rule reports, at the statement's source range:

- an unlabeled `break` that is the last statement of a case clause of an
  expression or type switch with at least one other statement; and
- a `return` that is the last statement of the body of a function
  declaration or function literal whose signature has no result list.

These are Staticcheck's conditions, with one exception: a break that ends a
case of an expression switch written directly in a for or range body is left
to `ineffective-break`, which reports exactly those. Removing such a break
would hide what is more likely a missing label, and leaving it to one rule
means each Staticcheck report comes from exactly one Glippy rule.

## Near Misses

These do not report, and each has a fixture: a case holding only a break, a
break followed by other statements, a break nested in an if statement, a
select case, a labeled break, breaks in expression switches directly in for
and range bodies, functions with results or named results, an empty body, a
return nested in an if statement, and a labeled return. Positive fixtures
cover a type switch in a loop, an expression switch nested in an if inside a
loop, a return in a function literal, a return that is the only statement,
and an unreachable trailing return after earlier statements.

## False-Positive Boundary

Every report is a statement whose removal leaves control flow unchanged: the
case or function ends right after it either way. When an earlier return
makes the statements before the last one unreachable, the last return is
still redundant, and removing it leaves the earlier return in place.

## Preset

The defect is noise rather than wrong behavior, so the rule joins the `style`
preset with the style category, like the other S1 ports.

## Tier, Generated Files, Versions, And Suppressions

The rule needs only syntax. It visits function declarations and function
literals, walks each body without entering nested literals, skips generated
files, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

The safe fixes `remove-break` and `remove-return` delete the statement and
the separator before it, from the end of the previous statement or the
opening brace. A comment that trails the previous statement on its line is
kept. The fix is withheld when a comment sits on its own line before the
statement, which would be removed, or after the statement on its line, which
would move to the previous line. A test applies every fix and type-checks
the result.

## Staticcheck Parity

Staticcheck's S1023 break and return test data give the same five reports
from both tools, and further fixtures for a type switch case, a select case
and a one-line function also match. The only difference is the loop case
above, where Staticcheck reports both S1023 and SA4011 and Glippy reports
only `ineffective-break`.

## Frequency, Cost, And Dogfood

A read-only run of the three S1 rules over the 261 modules under the private
application monorepo at `ae64a43e27` and the reusable `go-*` modules, with
packages that did not load skipped, reported one trailing return, in the
`Reset` method of `go-barcode`'s PDF417 reader. It is a real instance that
the author keeps on purpose so the empty method has a statement to cover,
with a Staticcheck `lint:ignore S1023` comment; the fix is withheld there
because of the comments, and keeping it needs a Glippy suppression. No
trailing break was reported; Staticcheck already enforces S1023 in seven of
the applications.

Each function body is walked once. The focused benchmark is
`BenchmarkRedundantJumpPackageAnalysis`.

## Compatibility

The `style` preset is not part of the default preset, so this new rule does
not change default output or any existing rule. The curated strict and
pedantic profiles, which enable `style`, now include it. It is a minor
change.
