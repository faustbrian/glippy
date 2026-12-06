# Identifier Naming Rule Admission, 2026-12-06

## Convention

Effective Go and Go Code Review Comments name things in MixedCaps:
no underscores, no ALL_CAPS constants, lower-case package names, and
initialisms such as ID, URL or HTTP kept in one case, as in `userID` and
`ServeHTTP`. Staticcheck reports names that break these conventions as
ST1003, with an `initialisms` setting, and leaves the check off by
default.

This is part of finishing Staticcheck parity for DEVELOP-6525. The
earlier parity table left ST1003 out of scope as noise, which the preset
policy does not allow: a correct but noisy rule belongs in the opt-in
`restriction` preset.

## Existing Coverage

`inconsistent-receiver-name` checks receiver names only. No Glippy rule
checks the spelling of declared names.

## Contract

The syntax rule ports Staticcheck's check, which it took from golint. It
checks:

- package names with an underscore (except a `_test` suffix) or an
  upper-case letter;
- function and method names, except functions without a body, functions
  marked `//export name` or `//go:linkname`, and Test, Benchmark,
  Example and Fuzz functions in test files;
- parameters and results of functions, methods and interface methods;
- names declared with `var`, `const`, `type` and `:=`, range variables
  declared with `:=`, and struct fields.

A name of five or more characters in ALL_CAPS with an underscore gets
"should not use ALL_CAPS in Go names; use CamelCase instead". Otherwise
the rule computes the conventional spelling: underscores between words
are dropped (one is kept between two digits), each later word is
capitalised, and words listed in the `initialisms` option are written in
one case. A name that differs from that spelling is reported with the
suggestion, prefixed with "should not use underscores in Go names" when
it has an underscore inside. `LastInsertId` and `kWh` are always
accepted. The option's default is Staticcheck's default `initialisms`
list.

## Near Misses

The catalog fixture is Staticcheck's CheckNames fixture extended with
methods, results, struct fields, interface methods, an embedded
interface, constants, types, `:=` declarations, range values, repeated
underscores and digits. The expected diagnostics are exactly the 32
messages Staticcheck v0.8.2 prints for it with `-checks ST1003`.
Further fixtures cover a custom `initialisms` list, test functions in a
test file, a MixedCaps package name and a generated file.

## Parity With Staticcheck

Covered: the rule matches Staticcheck message for message on the
fixture. `staticcheckparity config` now maps `initialisms` to the rule's
`initialisms` option; a subdirectory with a different list where the
rule is on is reported as not migrated, because rule options apply to
the whole module.

## Preset

`restriction`. Generated-looking names, names that mirror an external
API or wire format, and established code bases produce many reports,
which is also why Staticcheck leaves ST1003 off by default.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on files and declarations. It skips generated files,
supports Go 1.25 and later, and honours ordinary suppressions and
`//lint:ignore ST1003`.

## Fix

None. Renaming an exported name breaks its callers, and renaming a local
one is better left to gopls.

## Frequency, Cost, And Dogfood

A read-only run over the 10 mono applications (mono at ae64a43e27) and the
93 golib `go-*` modules reports 19 names, none in mono:

- 11 in go-identity: the exported `TotpUri`, `TotpUriRateSource` and
  `RecoverTotpUri` methods with their implementations and test doubles,
  and the `TotpUriRequest` and `TotpUriResult` types. They break the
  initialism convention; renaming them is an API change, so they are
  style findings, not defects.
- 7 spell Identity Provider as `IdP` (go-sso fields, a type, a function
  and a test constant, and a go-identity test variable). `IdP` is the
  domain's usual spelling, so these are the deliberate exceptions a
  suppression or a narrower `initialisms` list is for.
- 1 test double method `CommittedChunkId` in go-rabbitmq-streams, a
  convention miss.

Every report is a correct application of the convention and none is a
program defect, which is why the rule is opt-in. Each declaration costs
one pass over its names.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release.
