# Timing-Unsafe Compare Rule Admission, 2026-12-05

## Defect

`==`, `bytes.Equal`, and `strings.EqualFold` stop at the first differing
byte, so the time a comparison takes reveals how many leading bytes of a
guess were right. Against a MAC, a token, or an API key, an attacker who can
time responses recovers the expected value byte by byte. `crypto/subtle`'s
`ConstantTimeCompare` and `crypto/hmac`'s `Equal` take the same time
whatever the input. Part of DEVELOP-6618.

This record admits two rules: `timing-unsafe-mac-compare`, which needs no
heuristic, and `timing-unsafe-secret-compare`, an opt-in name-based check.

## Existing Coverage

`security/sensitive-sink` tracks configured sensitive types into logs,
errors, and URLs, not into comparisons. No rule reports the comparison.

## Choice Of Signal

The ticket offered three signals: configured sensitive types, the results of
`hmac.New(...).Sum`, and documented, opt-in naming heuristics.

- **HMAC sums** identify a MAC exactly, so they back the default-reachable
  rule.
- **Names** are the only way to find tokens, passwords, and API keys that
  have no type of their own, and they are noisy, so they back the opt-in
  rule.
- **Sensitive types** from `security/sensitive-sink` are configured in the
  policy rules' configuration, which core rules do not read. Neither the
  application monorepo nor golib configures sensitive types today, so the
  signal would find nothing; it can extend `timing-unsafe-secret-compare`
  later without changing its contract.

## `timing-unsafe-mac-compare` (suspicious)

The rule reports `==`, `!=`, `bytes.Equal`, `bytes.EqualFold`, or
`strings.EqualFold` when an operand is the `Sum` of a hash created with
`crypto/hmac.New` in the same function, directly or through local variables,
`string` and `[]byte` conversions, and hex, base64, or base32
`EncodeToString`. It does not report a comparison with a constant or `nil`,
or one where both operands are HMAC sums: double-HMAC verification, which
re-MACs both values under a fresh key before comparing them, makes the
comparison's timing independent of the secret. Near misses with fixtures: `hmac.Equal`,
`subtle.ConstantTimeCompare`, plain SHA-256 digests and `sha256.New().Sum`,
length comparisons, comparisons with `nil` and `""`, double-HMAC
verification, and test files.

A stored verifier, such as a MAC saved in a database row and later compared
with a freshly computed one, is reported when the fresh one is an HMAC sum
in the same function. That comparison still leaks timing to whoever
supplies the input being MACed, so the report stands; a design that
compares two values the attacker cannot influence can suppress it.

## `timing-unsafe-secret-compare` (restriction)

The rule reports the same comparisons when both operands are non-constant
strings or byte slices and one is named like a secret: its variable, field,
or method name contains the word token, secret, password, passwd, signature,
hmac, mac, csrf, otp, or apikey (or api followed by key), with words split at
camel case, digits, and underscores; the word `mac` also matches network
names such as `macAddr`, which are reported and need a suppression.
Comparisons with a constant are
presence or type checks and are not reported, and neither are normalization
checks that compare a value with a transformation of itself, such as
`strings.TrimSpace(token) == token` or a decode and re-encode round trip
through a local variable. Near misses with fixtures: comparisons with `""`
and `"bearer"`, unrelated names such as `stockName` and `Machine`, integers
named `tokenCount`, normalization checks, and test files.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included:

- `timing-unsafe-mac-compare` reported nothing, before and after the
  review fixes.
- `timing-unsafe-secret-compare` reported 94 findings before normalization
  checks were excluded. About a third were `strings.TrimSpace(x) != x`
  validation in an application's legacy import and `go-search`'s cursor encoding
  round trip; the remainder are configuration and state comparisons of
  fields named like `TokenEndpoint`, `OwnerToken`, and `TokenID`, and test
  helpers in `idempotencytest` and `kafkatest`. With the exclusion the rule
  reports 64 findings, 10 of them in the applications; the largest groups
  are `go-identity/password` comparing two stored credential records (15)
  and `go-identity/http` configuration checks (8). No comparison of an
  unguessable secret against attacker input was found, so nothing is
  filed.

Eight golib modules did not load and were not checked; the
`fixed-aead-nonce` record lists them.

## Presets

`timing-unsafe-mac-compare` is `suspicious`; `timing-unsafe-secret-compare`
is `restriction`, enabled only by exact ID. Both carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types for the callees and operand types. They visit binary
expressions and calls, skip test files, generated files, and packages with
type errors, support Go 1.25 and later, and honor ordinary suppressions.

## Fix

None automatic: `subtle.ConstantTimeCompare` returns an int and needs byte
slices, so the rewrite depends on the operand types.

## Compatibility

`timing-unsafe-mac-compare` is new in the `suspicious` preset and
`timing-unsafe-secret-compare` is a new opt-in rule. Neither changes the
`default` or `recommended` profiles, so this is a minor change.
