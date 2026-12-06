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
- a `tls.Config` literal that sets a non-nil `VerifyConnection` or
  `VerifyPeerCertificate` in the same literal as the skip, the documented
  way to replace the default verification with a custom one;
- a field named `InsecureSkipVerify` on another type; and
- test files, where `httptest` servers with self-signed certificates are the
  normal setup.

## Why The Exemption Is Syntactic

Three review cycles tried to accept a verifier that is assigned to the
field elsewhere in the function, matching the config by its variable and
field chain, and each found another way the check could be fooled: a skip
set before a rebinding, a `Clone()`, branches that set the verifier on only
one path, and configs built by constructor helpers. A data-flow proof that
a field-assigned verifier covers the same config the skip was set on is not
cheap or reliable enough, so the exemption is syntactic: only the
single-literal form is accepted. Everything else is reported on purpose,
including the field-assigned forms in either order, rebinding, switch
branches, value copies, and promoted fields one and two embedding levels
deep, each of which has a reported fixture. The finding's help says to set
the verifier in the same literal, or to suppress with the reason.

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
