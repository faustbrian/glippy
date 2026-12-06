# Weak Hash Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for a rule that reports MD5 and SHA-1 used for security:
passwords, signatures, tokens, HMAC keys, or integrity checks against an
attacker. gosec reports calls of `md5.New`, `md5.Sum`, `sha1.New`, and
`sha1.Sum` as G401, and imports of `crypto/md5` and `crypto/sha1` as G501
and G505, without telling security use apart from other use.

This record admits three rules: `weak-hash`, gosec's broad contract as an
opt-in restriction rule; `weak-hmac`, an opt-in restriction rule for HMACs;
and `weak-signature-hash`, a narrow default-reachable rule for signature
generation.

## Existing Coverage

No Glippy rule reports these hashes. `security/sensitive-sink` tracks
configured sensitive types into logs, errors, and URLs, and does not look at
hash choice.

## Telling Security Use Apart

A reference to MD5 or SHA-1 does not say what the digest is for.
`md5.Sum(body)` is the same expression whether the digest becomes an S3
`Content-MD5` header, a cache key, or a stored password hash, and checksums,
ETags, and password hashes are all stored, compared, and hex-encoded alike.
So reporting every use must be opt-in, and a default-reachable rule needs a
call site whose purpose is fixed by the API.

## `weak-hash` (restriction)

The rule reports every package-qualified reference to:

- `md5.New`, `md5.Sum`, `sha1.New`, and `sha1.Sum`, called or used as a
  value;
- the `crypto.MD5`, `crypto.SHA1`, and `crypto.MD5SHA1` hash identifiers,
  which cover `crypto.SHA1.New()`, the method value `crypto.SHA1.New`, and
  signer options; and
- the `crypto/x509` signature algorithms `MD5WithRSA`, `SHA1WithRSA`,
  `DSAWithSHA1`, and `ECDSAWithSHA1`.

Test files are not reported. Each form has a fixture. Near misses with
fixtures: `Size` and `BlockSize`, SHA-256 and `x509.SHA256WithRSA`, a local
`Sum` method, and a dot import of `crypto/md5`, which is not reported.
gosec G501 and G505 report the import itself; this rule reports the
references instead, so an import that is never used, or used only through a
dot import, is the remaining difference.

## `weak-hmac` (restriction)

The rule reports `hmac.New(md5.New, key)`, `hmac.New(sha1.New, key)`, and a
function literal that only returns `md5.New()` or `sha1.New()`. HMAC does
not rely on the hash's collision resistance, so these MACs are not broken:
NIST SP 800-131A Rev. 2, the current revision, rates HMAC with SHA-1 and a
key of at least 112 bits acceptable, and RFC 6151 section 2 says attacks on
HMAC-MD5 do not seem to indicate a practical vulnerability. NIST's proposed
2030 transition away from SHA-1 and the Rev. 3 initial public draft point to
retiring SHA-1 in new designs, which is future direction rather than a
current requirement. The rule is therefore opt-in, for a codebase that wants
SHA-256 or stronger for every new MAC. HOTP (RFC 4226) fixes HMAC-SHA1, and
TOTP (RFC 6238) uses it by default; such uses need a suppression. A
constructor passed through a variable, a parameter, a wrapper function, or a
dot import is not reported.

## `weak-signature-hash` (suspicious)

The narrow, default-reachable form is signature generation, whose purpose
the API fixes. SP 800-131A Rev. 2 Table 8 lists SHA-1 for digital signature
generation as "Disallowed, except where specifically allowed by NIST
protocol-specific guidance", and an MD5 or SHA-1 collision lets an attacker
get one document signed and present the signature on another. Signatures
that a legacy protocol mandates, such as TLS 1.0's MD5SHA1 handshake
signatures or OpenPGP and X.509 tooling that must emit SHA-1 signatures,
are still reported: they are the protocol-specific exception, so a
suppression has to name the protocol that requires them. The rule reports a
constant `crypto.MD5`, `crypto.SHA1`, or `crypto.MD5SHA1` passed as the hash
to `rsa.SignPKCS1v15` or `rsa.SignPSS`, or as the `crypto.SignerOpts` of a
three-parameter `Sign` method on a type that also has `Public`, as
`crypto.Signer` requires, such as `(*ecdsa.PrivateKey).Sign`, including the
`Hash` field of an `rsa.PSSOptions` literal. For `SignPSS`, a constant
non-zero `Hash` in its `rsa.PSSOptions` literal overrides the hash
argument, as the function does, so that `Hash` is checked instead. Verification is
legacy use that the standard still allows and is not reported. Near misses
with fixtures: SHA-256 and SHA-512, a hash chosen at run time, an Ed25519
key, `rsa.VerifyPKCS1v15` with SHA-1, `SignPSS` with `crypto.SHA1`
overridden to SHA-256 by its options, a `Sign` method on a type without
`Public`, and test files. `SignPSS` with `crypto.SHA256` overridden to
SHA-1 by its options is a positive.

## Why Password Hashing Is Not Admitted

The ticket also named password and credential hashing. A password hashed
with MD5 or SHA-1 is a real defect, but nothing in the call distinguishes it
from a checksum: the only signal is a variable name such as `password`,
which misses renamed values and reports unrelated ones. Without a typed
password value, such as one configured for `security/sensitive-sink`, the
rule could not be sound, so it is not admitted; `weak-hash` reports those
uses for a codebase that opts in.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included:

- `weak-hash` reported six findings, every one interoperability that a
  format or protocol fixes:

  | Location | Classification |
  | --- | --- |
  | `go-filesystem` local, sftp, decorator, memory: `md5.New` | content checksum for storage APIs that report MD5; suppress with that reason |
  | `go-identity/mfa` `totp.go`: `sha1.New` chosen by the algorithm switch | TOTP's RFC 6238 default; suppress |
  | `go-identity/risk/hibp` `candidate.go`: `sha1.Sum` | required by the Have I Been Pwned range API; suppress |

  No reference to `crypto.MD5`, `crypto.SHA1`, `crypto.MD5SHA1`, or the
  weak x509 algorithms was found.
- `weak-hmac` reported nothing: the TOTP code passes the SHA-1 constructor
  through a variable.
- `weak-signature-hash` reported nothing.

The 17 test files that use either package compute TOTP codes or contain SQL
that calls PostgreSQL's `md5()`, and are outside all three contracts.

## Presets

`weak-hash` and `weak-hmac` are `restriction`, enabled only by exact ID.
`weak-signature-hash` is `suspicious`. All three carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All three rules need types to identify package functions and constants.
`weak-hash` visits selectors; the others visit calls. They skip test files,
generated files, and packages with type errors, support Go 1.25 and later,
and honor ordinary suppressions.

## Fix

None. Changing the hash changes every stored digest and every peer that
checks it.

## Compatibility

`weak-signature-hash` is new in the `suspicious` preset; `weak-hash` and
`weak-hmac` are new opt-in rules. None changes the `default` or
`recommended` profiles, so this is a minor change; `strict` and `pedantic`
include `weak-signature-hash`.
