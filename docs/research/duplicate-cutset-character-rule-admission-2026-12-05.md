# Duplicate Cutset Character Rule Admission, 2026-12-05

## Defect

`strings.Trim`, `TrimLeft`, and `TrimRight` read their second argument as a
set of characters to remove, not as a prefix or suffix. A character listed
twice adds nothing to the set, so a repeat almost always means the argument
was written as a string to remove:

```go
host := strings.TrimLeft(url, "http://") // also strips a leading "h", "t", ...
```

For `"http://hthttp.example"` this returns `".example"` instead of
`"hthttp.example"`. The `bytes` package's `Trim`, `TrimLeft`, and
`TrimRight` take the same string cutset and behave the same way.

Staticcheck reports this as SA1024. This is part of the
[Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue)
for DEVELOP-6525.

## Existing Coverage

Two rules touch the same argument, and neither reports this mistake in
general.

`invalid-utf8-cutset` (SA1011) reports a constant `strings` set that is not
valid UTF-8. Staticcheck's SA1024 decodes each invalid byte to U+FFFD and so
also reports a set with two invalid bytes as a repeat. For the `strings`
functions this rule skips invalid bytes when it looks for repeats, so a set
such as `"\xff\xfe"` gets only the `invalid-utf8-cutset` finding. A set that
is both invalid and repeats a valid character, such as `"\xffaa"`, gets both
findings, because each names a separate mistake with a separate remedy; a
fixture covers it. `invalid-utf8-cutset` does not check the `bytes`
functions, so for those this rule counts each invalid byte as U+FFFD, as
Staticcheck does, and `bytes.Trim(data, "\xfe\xfe")` reports here.

`exact-suffix-as-cutset` reports the narrower case where a
`strings.HasSuffix` guard proves the argument is an exact suffix, and offers
an unsafe `TrimSuffix` rewrite. When that suffix also repeats a character,
both rules report: `exact-suffix-as-cutset` on the function name with its
rewrite, and this rule on the argument. Applying the rewrite removes both
findings, because the rule does not check `TrimSuffix`. A fixture covers
all three rules on one file. Neither existing rule's findings change.

## Contract

The rule reports the second argument of a direct call to `strings.Trim`,
`strings.TrimLeft`, `strings.TrimRight`, `bytes.Trim`, `bytes.TrimLeft`, or
`bytes.TrimRight` when the argument is a compile-time string constant in
which a character occurs more than once. For the `strings` functions,
invalid UTF-8 bytes are not counted; for the `bytes` functions, each counts
as U+FFFD. Named constants and parenthesized constants count. The message is Staticcheck's: "cutset
contains duplicate characters".

## Near Misses

These do not report, and each has a fixture: the empty set, one character,
a non-ASCII character alone, distinct characters, `TrimPrefix`,
`TrimSuffix`, `IndexAny`, `ContainsAny`, `TrimFunc`, a non-constant set, a
set held in a local variable, invalid bytes only in a `strings` set
(repeated or not), one invalid byte in a `bytes` set, a combining sequence
that does not repeat a code point, and same-named methods and package
functions.

## Parity With Staticcheck

On Staticcheck's SA1024 fixture the rule reports exactly Staticcheck's
positive, `strings.TrimLeft(s, "http://")`. On the wider parity fixture
the differences are deliberate:

- Staticcheck follows a constant held in a local variable; the rule checks
  only constants written in the call, like `invalid-utf8-cutset`.
- Staticcheck checks only the `strings` package; the rule also checks the
  `bytes` functions, which take the same cutset.
- Staticcheck counts invalid bytes in a `strings` set as repeated U+FFFD;
  the rule leaves them to `invalid-utf8-cutset`.
- Staticcheck follows a local variable that holds the function, as in
  `trim := strings.Trim` followed by `trim(s, "aa")`; the rule checks only
  direct calls, and a fixture records that it does not report this.

## Preset

The rule joins the `suspicious` preset with the correctness and suspicious
categories, as `invalid-utf8-cutset` did. A repeated character is almost
always a misread API, but promoting a rule to the default preset is an
adoption-affecting change, so it starts where the `strict` and `pedantic`
profiles enable it.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the callee and the constant. It visits call
expressions. It skips generated files and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

No fix is offered. Removing the repeated characters keeps behavior, since
the argument is a set, but it would hide the likely mistake. Switching to
`TrimPrefix` or `TrimSuffix` is usually what was meant, but it changes
behavior, and which one depends on the call.

## Frequency, Cost, And Dogfood

A read-only run over every Go module in the private application monorepo at
`ae64a43e27`, every module under the local `go-*` checkouts, and Glippy
itself reported nothing. Eight `go-*` modules did not load because their
local dependencies are out of step (`go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`), so
they were not fully checked. The check is one constant lookup and a scan of
a short string per matching call.

## Compatibility

This is a new rule in the `suspicious` preset. It does not change the
`default` preset or the `default` or `recommended` profiles, so it is a
minor change. The `strict` and `pedantic` profiles now include it.
