# Invalid Listen Address Rule Admission, 2026-12-04

## Defect

`http.ListenAndServe` needs a `host:port` address. A constant without a
valid port, such as `"localhost"` or `"localhost:8080/"`, makes the server
fail to start.

Staticcheck reports this as SA1020. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6521.

## Existing Coverage

`unsafe-host-port` reports `fmt.Sprintf` building an address that breaks
for IPv6; it does not validate constant addresses.

## Contract

The rule reports a constant address passed to `net/http.ListenAndServe` or
`ListenAndServeTLS` that is not empty and that `net.SplitHostPort` rejects,
or whose port is not empty and neither a number from 0 to 65535 nor a
service name of 1 to 15 letters, digits, and inner single hyphens with at
least one letter.

## Near Misses

These do not report, and each has a fixture: `"localhost:8080"`, `":8080"`,
`":http"`, `"localhost:http"`, `"local_host:8080"` (the host is not
checked), `""`, `":"` and `"localhost:"` (an empty port picks a free port),
`":http-alt"`, and non-constant addresses.

## Parity With Staticcheck

On Staticcheck's SA1020 fixture the rule reports exactly Staticcheck's
positives. It differs in two places, both to avoid false positives.
Staticcheck rejects every service name with a hyphen, so it reports
`":http-alt"`, a registered service name; the rule accepts single inner
hyphens, as service names allow. Staticcheck also reports an empty port such
as `":"`, which Go accepts and resolves to a free port; the rule does not.

Staticcheck follows a constant held in a local variable and a call through
a function value; the rule checks only constants passed directly to a
direct call.

## Fix

No fix is offered. The intended value is a program decision.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories. The mistake is almost always a bug, but adding a rule to the
default preset is an adoption-affecting change under the compatibility
policy. Like the other correctness-category rules admitted this cycle, it
starts in `suspicious`, which the `strict` and `pedantic` profiles enable,
and can be promoted in a separate, announced change.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the constant value. It visits
call expressions, skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Frequency, Cost, And Dogfood

A read-only run over the private application monorepo's Go modules at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy itself
reported nothing. Six `go-*` modules did not load because their local
dependencies are out of step (`go-identity/oauth`, `go-identity/reference`,
`go-passkey`, and the three `go-scim` modules), so they were not checked.
The rule guards against a rare but certain mistake rather than an existing
backlog. Each call costs a callee lookup and, only for a constant argument,
one standard-library parse. The focused benchmark for the six constant
argument rules is `BenchmarkConstantArgumentRulesPackageAnalysis`.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a minor
change. The `strict` and `pedantic` profiles now include it.
