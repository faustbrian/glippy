# Weak Hash Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for a rule that reports MD5 and SHA-1 used for security:
passwords, signatures, tokens, HMAC keys, or integrity checks against an
attacker. gosec reports these as G401 for calls to `md5.New`, `md5.Sum`,
`sha1.New`, and `sha1.Sum`, and as G501 and G505 for importing
`crypto/md5` and `crypto/sha1`. gosec does not tell security use apart from
other use; it reports every call and every import.

## Existing Coverage

No Glippy rule reports these packages. `security/sensitive-sink` tracks
configured sensitive types into logs, errors, and URLs, and does not look at
hash choice.

## Telling Security Use Apart

The ticket asked for a definition that separates security use from
checksums, ETags, and cache keys. The call site does not carry that
information. `md5.Sum(body)` is the same expression whether the digest
becomes an S3 `Content-MD5` header, a cache key, or a stored password hash.
The candidate signals all fail:

- **Where the digest goes.** A digest stored in a column, compared with
  another, or encoded as hex is how checksums, ETags, and password hashes are
  all used.
- **HMAC.** `hmac.New(sha1.New, key)` is not a weak construction. HMAC-SHA1
  stays a secure MAC because HMAC does not rely on collision resistance, and
  RFC 4226 and RFC 6238 require it for HOTP and TOTP.
- **Names.** Variable names such as `token` or `password` near a hash call
  would need a heuristic list, and a missed name hides the real case while a
  matched name reports interop code.

Reporting every use, as gosec does, needs a reviewed exception for each
interoperability use, so the rule would be a package ban rather than a
defect detector.

## Frequency And Classification

A read-only search of the 10 application modules in the monorepo and the
256 golib modules, nested modules included, found six non-test files that import either package, and every
use is interoperability that a protocol or format fixes:

| Module | Use | Classification |
| --- | --- | --- |
| `go-filesystem` local, sftp, decorator, memory | MD5 content checksum for storage APIs that report MD5 | interoperability checksum |
| `go-identity/mfa` | SHA-1 as the HMAC hash in the RFC 6238 TOTP profile | required by the standard, secure under HMAC |
| `go-identity/risk/hibp` | SHA-1 prefix for the Have I Been Pwned range API | required by the external API |

The 17 test files that import either package compute TOTP codes with
HMAC-SHA1 for assertions, or contain SQL that calls PostgreSQL's `md5()` to
generate fixture rows. None of them is a security use. The application
monorepo has no use at all.

There is no true positive. A rule that reports every use would produce six
reports, all needing suppression, and a rule that tries to find security use
has no signal that separates it at the call site.

## Decision

Rejected. The hash function is chosen by the format being implemented in
every observed case, and the defect, using a broken hash to protect a secret,
cannot be told apart from a checksum without knowing what the digest is for.
Password storage is the case worth catching, and a rule that requires
password hashing through a configured set of algorithms would need the
password values to be typed; that belongs with `security/sensitive-sink`'s
typed configuration if a repository adopts it, not with a hash ban.

A team that wants gosec's behavior can ban the packages with
`api/forbidden-call` or an import restriction in its own policy.
