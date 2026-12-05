# TLS Insecure Skip Verify Rule Admission, 2026-12-05

## Defect

`tls.Config{InsecureSkipVerify: true}` makes a TLS client accept any
certificate for any host name. Anyone on the network path can then present
their own certificate, read the traffic, and change it. The setting usually
starts as a workaround for a self-signed or private-CA certificate and stays
in production. gosec reports it as G402. Part of DEVELOP-6609.

## Existing Coverage

No Glippy rule reports it. `go vet` does not.

## Contract

The rule reports:

- a `crypto/tls.Config` composite literal, by value or behind `&`, whose
  `InsecureSkipVerify` field is the constant `true`; and
- an assignment `x.InsecureSkipVerify = true` to the field of a `tls.Config`,
  including a field promoted from an embedded `*tls.Config`, with one
  finding per target of a parallel assignment.

The finding sits on the key-value pair or the assignment target.

## Near Misses

Each has a fixture:

- a value that is not constant, such as `InsecureSkipVerify: insecure` read
  from configuration, because the caller chose it;
- the constant `false`;
- a config that the same function gives a non-nil `VerifyConnection` or
  `VerifyPeerCertificate`, the documented way to replace the default
  verification with a custom one, in any combination of literal and field
  assignment: both in one literal, a literal bound to `cfg` followed by
  `cfg.VerifyPeerCertificate = pin`, a literal setting the verifier
  followed by `cfg.InsecureSkipVerify = true`, a literal assigned to a field
  such as `h.tls`, and a promoted field. The config is matched by its whole
  variable and field chain, by object identity and with each embedded
  field step, so `e.client.InsecureSkipVerify` with
  `e.server.VerifyConnection` is still reported;
- a field named `InsecureSkipVerify` on another type; and
- test files, where `httptest` servers with self-signed certificates are the
  normal setup.

A literal that sets `VerifyConnection: nil` is still reported.

The exemption is refused, and the setting reported, when the chain or any
prefix of it is bound more than once in the function, when the verifier is
assigned before the binding, or when the config is copied before the
verifier is set. Fixtures cover each refusal: a `switch` whose pinned case
sets a verifier and whose default case does not; a verifier literal
rebound to an insecure one; `a.VerifyConnection = x; a = other;
a.InsecureSkipVerify = true`; the same through a rebound prefix `h`; and a
value copy taken before the verifier is assigned. A promoted field two
embedding levels deep is matched both when reported and when exempt.

## Difference From gosec

gosec G402 also reports a `MinVersion` below TLS 1.2 and weak cipher suites.
Go has defaulted clients to TLS 1.2 since Go 1.18 and servers since Go 1.22,
and these settings are not part of this candidate. gosec reports tests too;
this rule does not.

## False-Positive Boundary

A library option that lets its caller switch verification off on purpose is
reported, because the rule cannot see that the option is opt-in. Such an
option needs one reviewed suppression. Verification switched off through a
variable is not reported.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported four findings, all in
`go-queue`:

| Location | Classification |
| --- | --- |
| `redisdb/options.go` `WithSkipTLSVerify`, literal and assignment | deliberate opt-in option, documented as unsafe; suppress |
| `adapters/redisstream/options.go` `WithSkipTLSVerify`, literal and assignment | the same option in the stream adapter; suppress |

Both already carry a gosec suppression comment. The 32 test-file uses are
outside the contract. No application sets the field.

## Preset

`suspicious`, with the safety and suspicious categories, like other rules
that report code that is usually but not always wrong. It is not in
`correctness`, because a deliberate opt-in exists.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to identify `tls.Config` and constant values. It visits
composite literals and assignments, skips generated files and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. The right replacement, a certificate pool or a custom verifier, depends
on the deployment.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
