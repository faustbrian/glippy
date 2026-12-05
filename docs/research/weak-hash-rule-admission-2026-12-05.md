# Weak Hash Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for a rule that reports MD5 and SHA-1 used for security:
passwords, signatures, tokens, HMAC keys, or integrity checks against an
attacker. gosec reports calls of `md5.New`, `md5.Sum`, `sha1.New`, and
`sha1.Sum` as G401, and imports of `crypto/md5` and `crypto/sha1` as G501
and G505, without telling security use apart from other use.

This record admits two rules: `weak-hash`, gosec's broad contract as an
opt-in restriction rule, and `weak-hmac`, a narrow form for the suspicious
preset.

## Existing Coverage

No Glippy rule reports these packages. `security/sensitive-sink` tracks
configured sensitive types into logs, errors, and URLs, and does not look at
hash choice.

## Telling Security Use Apart

The call site does not say what a digest is for. `md5.Sum(body)` is the same
expression whether the digest becomes an S3 `Content-MD5` header, a cache
key, or a stored password hash. Where the digest goes does not help either:
checksums, ETags, and password hashes are all stored, compared, and encoded
as hex. So no default-reachable rule can report every security use and
nothing else.

## `weak-hash` (restriction)

The rule reports every qualified reference to `New` or `Sum` of
`crypto/md5` or `crypto/sha1`, called or used as a value, outside test
files. A codebase that wants gosec's behavior enables it by exact ID and
suppresses each reviewed interoperability use with its reason. `Size`,
`BlockSize`, dot imports, and SHA-256 are not reported. Each has a fixture.

## `weak-hmac` (suspicious)

The narrow form is a new MAC built directly on a weak hash:
`hmac.New(md5.New, key)`, `hmac.New(sha1.New, key)`, or a function literal
that only returns `md5.New()` or `sha1.New()`. HMAC's construction keeps
HMAC-SHA1 unforgeable in practice, so this is not a broken MAC today, but
NIST SP 800-131A and current protocols require SHA-256 or stronger for new
MACs, and writing the weak constructor directly into `hmac.New` is almost
always an unexamined default. Where a protocol fixes the hash, as RFC 4226
and RFC 6238 do for HOTP and TOTP, the use needs a suppression with that
reason. A hash constructor chosen through a variable or a parameter, as an
algorithm switch does, is not reported, and neither are SHA-256, `hmac.Equal`,
or test files. Each has a fixture.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported six `weak-hash` findings
and no `weak-hmac` finding:

| Location | Classification |
| --- | --- |
| `go-filesystem` local, sftp, decorator, memory: `md5.New` | content checksum for storage APIs that report MD5; suppress with that reason |
| `go-identity/mfa` `totp.go`: `sha1.New` chosen by the algorithm switch | RFC 6238 TOTP profile; suppress |
| `go-identity/risk/hibp` `candidate.go`: `sha1.Sum` | required by the Have I Been Pwned range API; suppress |

Every finding is interoperability that a format or protocol fixes, which is
why the broad rule is opt-in. The TOTP code passes the SHA-1 constructor
through a variable, so `weak-hmac` does not report it. The 17 test files
that use either package compute TOTP codes or contain SQL that calls
PostgreSQL's `md5()`, and are outside both contracts.

## Presets

`weak-hash` is `restriction`, enabled only by exact ID. `weak-hmac` is
`suspicious`. Both carry the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

Both rules need types to identify the package functions. `weak-hash` visits
selectors and `weak-hmac` visits calls. Both skip test files, generated
files, and packages with type errors, support Go 1.25 and later, and honor
ordinary suppressions.

## Fix

None. Changing the hash changes every stored digest and every peer that
checks it.

## Compatibility

`weak-hmac` is new in the `suspicious` preset and `weak-hash` is a new
opt-in rule. Neither changes the `default` or `recommended` profiles, so
this is a minor change; `strict` and `pedantic` include `weak-hmac`.
