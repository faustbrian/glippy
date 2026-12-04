# Invalid UTF-8 Cutset Rule Admission, 2026-12-04

## Defect

`strings.Trim` and its relatives read their second argument as a set of
Unicode code points. An invalid UTF-8 byte in the set decodes to
`utf8.RuneError`, so the set matches every invalid byte in the string and the
U+FFFD character, not just the byte written:

```go
strings.TrimRight(value, "\xff") // also trims 0xFE, 0x80, and U+FFFD
```

The `bytes` package's equivalents decode the set the same way, so moving the
call there does not help; comparing bytes directly does.

Staticcheck reports this as SA1011. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

No Glippy rule checks cutsets for valid UTF-8; `exact-suffix-as-cutset` covers a different mistake.

## Contract

The rule reports the constant second argument of `strings.IndexAny`,
`LastIndexAny`, `ContainsAny`, `Trim`, `TrimLeft`, or `TrimRight` when it is
not valid UTF-8.

## Near Misses

These do not report, and each has a fixture: valid ASCII and non-ASCII
sets, a set held in a variable, non-constant sets, and `strings.TrimPrefix`,
which compares bytes.

## Parity With Staticcheck

On Staticcheck's SA1011 fixture the rule reports exactly Staticcheck's
positives. Staticcheck follows a constant held in a local variable; the rule
checks only constants passed directly.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The misuse is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the constant. It visits call expressions. It skips generated files and packages with type errors, supports Go
1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Whether to compare bytes directly or write a valid set
is a program decision.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked. The focused benchmark for this batch is
`BenchmarkMisusedAPIRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
