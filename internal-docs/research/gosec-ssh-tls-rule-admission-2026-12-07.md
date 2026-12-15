# gosec SSH And TLS Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers the SSH and TLS
handshake group: G106, G408, and G123. It admits three rules.

| gosec | Glippy rule | Preset |
| --- | --- | --- |
| G106 | `ssh-insecure-host-key` | suspicious |
| G408 | `ssh-stateful-public-key-callback` | suspicious |
| G123 | `tls-verify-peer-resumption` | suspicious |

Each rule was checked against gosec's `testutils` samples for its ID.

## Existing Coverage

`tls-insecure-skip-verify` reports clients that switch certificate
verification off, and exempts a literal that sets `VerifyConnection` or
`VerifyPeerCertificate`. No rule looked at SSH host keys, public key
callbacks, or session resumption.

## `ssh-insecure-host-key` (G106)

`ssh.InsecureIgnoreHostKey` returns a callback that accepts every server
key, so anyone on the network path can impersonate the server and capture
the credentials the client sends. The rule reports every package-qualified
reference to `golang.org/x/crypto/ssh.InsecureIgnoreHostKey`, called or used
as a value; gosec reports the call. Near misses with fixtures:
`ssh.FixedHostKey`, a dot import, a local method with the same name, and
test files, which commonly connect to throwaway servers.

## `ssh-stateful-public-key-callback` (G408)

An SSH server calls `ServerConfig.PublicKeyCallback` for every key a client
offers, including keys it only queries and never proves it holds. Code that
records the key outside the call and later trusts the record as the
authenticated identity can be bypassed: CVE-2024-45337 (GO-2024-3321).
The field's documentation says a call "does not guarantee that the key
offered is in fact used to authenticate" and tells callers to store such
data in a `Permissions.Extensions` entry; newer versions of the package add
`VerifiedPublicKeyCallback`, which runs only after the client proves it
holds the key.

gosec G408 runs on SSA and reports a closure stored to the field when it
writes to a captured variable, a package variable, or a field, element, map
entry, or channel reached through one. The rule reports the same writes
syntactically: a function literal written directly as the
`PublicKeyCallback` of a `ServerConfig` literal or field assignment, whose
body, outside nested function literals, assigns to, increments, or sends on
a variable declared outside the literal, or on a field, element, map entry,
or dereference rooted at one. It reports the first such statement.

Differences from gosec, and what the rule shares with it:

- gosec matches any type named `ServerConfig`, as its samples declare a
  local one; this rule matches only `golang.org/x/crypto/ssh.ServerConfig`.
- A named function or a callback built elsewhere is not checked, matching
  gosec's samples, which expect no finding for a named function.
- State changed through a call, such as a method that stores the key, is not
  reported.
- Like gosec, it reports writes to another package's variable, such as
  `auth.LastKey = key`, and `for _, outer = range ...` loops that assign
  outer variables. It also covers the field promoted through a struct that
  embeds `ServerConfig`, and `ServerAuthCallbacks.PublicKeyCallback` in
  newer versions of the package, whose literal may be positional because
  the type has only exported fields.

Every gosec sample is reproduced with the real package type: the five
positives (package variable, field of a captured pointer, map entry, slice
element, nested field) and the five negatives (a pure check, data returned
in `Permissions`, a read-only captured map, and two named functions). More
near misses with fixtures: a local variable, a named result, a write inside
a nested function literal, a write through `*new(int)`, a callback held in a
parameter, a nil callback, a look-alike struct type, and test files.

## `tls-verify-peer-resumption` (G123)

`crypto/tls` documents that `VerifyPeerCertificate` "is not invoked on
resumed connections", including connections resumed across Configs from
`Clone`, so a peer the callback would reject can reconnect with a session
ticket from an earlier connection. `VerifyConnection` runs on every
connection. The callback matters on a resumed connection only when one can
resume: a client resumes only with a `ClientSessionCache`, and a server
calls `VerifyPeerCertificate` only when `ClientAuth` requests client
certificates. The rule therefore reports a `tls.Config` literal that sets a
non-nil `VerifyPeerCertificate` and either a non-nil `ClientSessionCache`
or a `ClientAuth` other than the constant `NoClientCert`, a non-constant
value counting, without also setting a non-nil `VerifyConnection` or
`SessionTicketsDisabled: true`. A pinning client such as
`{InsecureSkipVerify: true, VerifyPeerCertificate: pinLeaf}` never
resumes and is not reported; gosec reports it.

gosec G123 tracks field stores through SSA and also follows
`GetConfigForClient`. The rule checks only the composite literal, so a field
assigned after the literal neither causes nor suppresses a finding; this is
documented. Near misses with fixtures: a literal with neither a session
cache nor client authentication, `ClientAuth: tls.NoClientCert` with a nil
cache, `SessionTicketsDisabled: true`, a non-nil `VerifyConnection`, a nil
`VerifyPeerCertificate`, another field, another type, and test files. A
constant and a non-constant `ClientAuth`, a constant and a non-constant
`ClientSessionCache`, a non-constant `SessionTicketsDisabled`, a nil
`VerifyConnection`, and an element of a `[]*tls.Config` literal are
positives.

## Frequency And Classification

A capped, read-only run of the three rules over the 10 application modules
in the external application codebase and the 248 golib modules, nested
modules included, found no findings. A search of the same sources for
`InsecureIgnoreHostKey`, `PublicKeyCallback`, and `VerifyPeerCertificate`
outside test files found one near miss: a check that rejects a
`tls.Config` that sets `VerifyPeerCertificate`.

## Presets

All three rules are suspicious, as the ticket suggests for G106. The other
two report a configuration that is wrong on its face, with a narrow
syntactic contract, so they join it. All three carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All three rules need types to identify the SSH and TLS packages.
`ssh-insecure-host-key` visits selectors, `ssh-stateful-public-key-callback`
visits composite literals and assignments, and `tls-verify-peer-resumption`
visits composite literals. They skip test files, generated files, and
packages with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

None. The replacement host key check, the `Permissions` data, and the
`VerifyConnection` callback all depend on the application.

## Compatibility

All three rules are new in the `suspicious` preset. None changes the
`default` or `recommended` profiles, so this is a minor change; `strict` and
`pedantic` include them.
