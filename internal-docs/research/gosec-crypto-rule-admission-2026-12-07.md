# gosec Crypto Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers the cryptography
group: G402 (the TLS minimum version and cipher suites), G403, G405, G406,
and the import blocklist G502, G503, G504, G506, and G507. It admits six
rules and rejects two checks.

| gosec | Glippy rule | Preset |
| --- | --- | --- |
| G403 | `weak-rsa-key` | suspicious |
| G405 | `weak-cipher` | suspicious |
| G406 | `weak-legacy-hash` | suspicious |
| G402 versions | `tls-weak-version` | suspicious |
| G402 cipher suites | `tls-weak-cipher-suite` | suspicious |
| G502, G503, G506, G507 | `weak-crypto-import` | restriction |
| G402 `PreferServerCipherSuites` | none | rejected |
| G504 | none | rejected |

Each rule was checked against gosec's `testutils` samples for its ID.

## Existing Coverage

`tls-insecure-skip-verify` covers the `InsecureSkipVerify` half of G402.
`weak-hash` covers G401, and its record already chose to report references
rather than imports for G501 and G505. `deprecated-identifier-use` reports
imports of the deprecated `golang.org/x/crypto/md4` and `ripemd160`
packages, as Staticcheck's SA1019 does. No rule reported key sizes, DES,
RC4, TLS versions, or cipher suites.

## `weak-rsa-key` (G403)

NIST SP 800-131A Rev. 2 disallows RSA keys shorter than 2048 bits for
signature generation and key establishment. Go 1.24 refuses keys below 1024
bits unless `GODEBUG=rsa1024min=0`, so the remaining case is 1024 to 2047
bits. The rule reports `rsa.GenerateKey` and `rsa.GenerateMultiPrimeKey`
called with a constant size below 2048, including a named constant. gosec
checks only `GenerateKey` with an integer literal, so this rule is a
superset. Near misses with fixtures: 2048, 4096 and 3072 bits, a size held
in a parameter, another `crypto/rsa` call, a local function, and test files.

## `weak-cipher` (G405) and `weak-legacy-hash` (G406)

DES has a 56-bit key, Triple DES a 64-bit block that Sweet32 exploits and
that SP 800-131A Rev. 2 disallowed for encryption after 2023, and RFC 7465
prohibits RC4 in TLS. MD4 is broken; RIPEMD-160 is not broken, but its
160-bit output gives only an 80-bit collision bound, and
`golang.org/x/crypto` deprecates both `md4` and `ripemd160` and keeps them
only for legacy systems, so RIPEMD-160's message calls it a legacy hash
rather than a broken one. Following `weak-hash`, both rules report every
package-qualified reference to `des.NewCipher`, `des.NewTripleDESCipher`,
`rc4.NewCipher`, `md4.New`, and `ripemd160.New`, called or used as a value,
and `weak-legacy-hash` also reports the `crypto.MD4` and `crypto.RIPEMD160`
hash identifiers where they are used to hash: as the receiver of `New` or
`HashFunc`, or passed as a `crypto.Hash` argument. A comparison such as
`h == crypto.MD4`, which rejects the hash, is not reported; gosec reports
the calls. Near misses with fixtures:
`des.BlockSize`, the `des.KeySizeError` type, `md4.Size`, `crypto.SHA256`,
a comparison with `crypto.MD4`, `Available()`, a conversion, a slice
element, an `any` or variadic argument, AES and SHA-256, a dot import, and
test files.

Unlike `weak-hash`, a reference to these functions has no ordinary
non-security use that the call site cannot distinguish: they exist only for
the legacy protocols that fix them. That is why these rules are suspicious
while `weak-hash` is a restriction rule. A legacy use, such as NTLM's MD4 or
a Bitcoin address's RIPEMD-160, needs a suppression that names the format.

## `weak-crypto-import` (G502, G503, G506, G507)

gosec reports the import itself. The rule reports every import of
`crypto/des`, `crypto/rc4`, `golang.org/x/crypto/md4`, and
`golang.org/x/crypto/ripemd160` in a non-test file, including blank and dot
imports, which the reference rules cannot see. It duplicates the reference
rules for ordinary imports, and `deprecated-identifier-use` for the md4 and
ripemd160 imports, which its limitations name, so it is a restriction rule
for a codebase that wants gosec's import-level contract. It needs only the
import paths, so it is a syntax-tier rule.

## `tls-weak-version` (G402)

RFC 8996 deprecates TLS 1.0 and 1.1 and NIST SP 800-52 Rev. 2 requires
TLS 1.2 or later. Since Go 1.22 a `tls.Config` without `MinVersion`
negotiates TLS 1.2 or later for clients and servers, so the old versions
return only through an explicit `MinVersion` below TLS 1.2, or a
`MaxVersion` that caps the connection below it. The rule reports either as
a constant in a `tls.Config` literal or a plain field assignment. A zero
version selects Go's defaults and is not reported.

Two gosec behaviours are not followed:

- gosec's intermediate profile also reports `MaxVersion: tls.VersionTLS12`.
  Capping at TLS 1.2 disables TLS 1.3 but leaves a version the standards
  still allow, so reporting it in a suspicious rule would report correct
  configurations.
- gosec follows a variable's initializer. A variable can be reassigned
  between its initializer and the literal, so only constants are checked.

Near misses with fixtures: a zero version, TLS 1.2 and 1.3, a parameter, a
compound assignment, an unrelated key, and test files. gosec's samples that
expect findings for constants are reproduced; its sample that resolves
`var lowMax uint16 = tls.VersionTLS10` is the documented difference.

## `tls-weak-cipher-suite` (G402)

Go's default TLS 1.2 suites are already safe, so a `CipherSuites` list adds
risk only by naming a suite without forward secrecy or with CBC, RC4, or
Triple DES. The rule reports each constant element of a `CipherSuites`
composite literal, in a `tls.Config` literal or field assignment, whose ID
`tls.CipherSuiteName` names a suite outside Mozilla's intermediate
configuration, the list gosec G402 uses. Resolving the value, rather than
the identifier, also catches a named constant and an integer literal such
as `0x0005`. Near misses with fixtures: intermediate and TLS 1.3 suites,
including `0x1301`, a list held in a variable, a variable element, an ID
`crypto/tls` does not know, a slice that is not assigned to
`CipherSuites`, and test files. Keyed slice elements and dot imports of
`crypto/tls` are positives.

## Rejected Checks

- **G402 `PreferServerCipherSuites`.** gosec reports the field set to
  false. Go 1.18 made the field a no-op, and `crypto/tls` documents it as
  "a legacy field and has no effect". Glippy supports Go 1.25 and later, so
  every report would be a configuration that changes nothing.
- **G504 `net/http/cgi`.** gosec blocks the import for the httpoxy flaw,
  CVE-2016-5386, which affects Go before 1.6.3. Go has dropped the `Proxy`
  request header in `net/http/cgi` since then (issue 16405), so the import
  carries no defect on any Go version Glippy supports.

## Frequency And Classification

A capped, read-only run of all six rules over the 10 application modules in
the external application codebase and the 248 golib modules, nested modules
included, found no findings. A search of the same sources for `crypto/des`,
`crypto/rc4`, `md4`, `ripemd160`, `InsecureIgnoreHostKey`,
`VersionTLS10`, `VersionTLS11`, `CipherSuites`, and `GenerateKey` found
only near misses: a TLS client that copies and validates a cipher suite list
against `tls.CipherSuites()`, and ECDSA and Ed25519 key generation. The
modules whose packages did not type-check against their current
dependencies were skipped, as every type-aware rule skips them.

## Presets

The ticket's suggestion is followed: G403, G405, G406, and G402 are
suspicious, and the import blocklist is a restriction rule. All six rules
carry the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

Five rules need types to identify package functions, constants, and the
`tls.Config` type: `weak-rsa-key` visits calls, `weak-cipher` and
`weak-legacy-hash` visit selectors, and the TLS rules visit composite
literals and assignments; they also skip packages with type errors.
`weak-crypto-import` is a syntax-tier rule that visits files. All six skip
test files and generated files, support Go 1.25 and later, and honor
ordinary suppressions.

## Fix

None. Changing a key size, cipher, hash, TLS version, or suite list changes
what peers can interoperate with.

## Compatibility

Five rules are new in the `suspicious` preset and one is a new opt-in
restriction rule. None changes the `default` or `recommended` profiles, so
this is a minor change; `strict` and `pedantic` include the suspicious rules.
