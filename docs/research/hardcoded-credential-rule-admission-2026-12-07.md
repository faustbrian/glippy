# Hardcoded Credential Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers G101, hardcoded
credentials, and admits `hardcoded-credential` as a restriction rule.

## Existing Coverage

`security/sensitive-sink` follows configured sensitive types into logs,
errors, and URLs, and its documentation defers credential literals to
gosec. No rule reported credentials written in source.

## Contract

The rule follows gosec G101's two checks:

- **Known formats.** A string literal in an assignment, a declaration, an
  equality comparison, or a keyed composite literal value that matches one of
  gosec's credential patterns: private key headers, AWS, GitHub, Google,
  Slack, Stripe, Square, Twilio, Telegram, Mailgun, Mailchimp, Heroku, and
  Twitter keys and tokens, generic API key and secret assignments in the
  text, and a password in a URL.
- **Named secrets.** A string literal of at least 8 bytes in the same
  positions, bound to a name or key that matches gosec's pattern,
  `passwd|pass|password|pwd|secret|token|pw|apikey|bearer|cred` without
  case, and random-looking.

gosec decides "random-looking" with the zxcvbn password strength estimate
of the first 16 bytes: at least 80 bits, or at least 40 bits at 3 or more
bits per byte. Glippy has no zxcvbn dependency and adds none, so the rule
uses the Shannon entropy of the same 16 bytes with the same thresholds.
Shannon entropy reaches at most 4 bits per byte over 16 bytes, so only the
second condition can hold; the two estimates disagree on some borderline
strings, which the rule's documentation says. Like gosec, names match as
substrings, so `pw` also matches names such as `upward`.

The rule reports the string literal rather than the whole statement, so a
suppression covers exactly the value.

Near misses with fixtures: a low-entropy default such as `changeme`, a
repeated character, a short value, an environment lookup, a non-matching
name, a literal in a multi-value assignment under a non-matching name,
values from a map, an ordering comparison, a positional composite literal,
an unkeyed slice, a non-string value, and test files, which need fake
credentials. The AWS key, GitHub token, private key header, and URL
password formats have fixtures, built so the test source itself holds no
complete credential that a repository scanner would flag; the other
patterns are gosec's regular expressions unchanged.

## Frequency And Classification

A capped, read-only run over the 10 application modules in the private
application monorepo and the 248 golib modules, nested modules included,
first used Shannon entropy alone and reported 237 findings. Almost all were
text under credential-like names: SQL statements, header names such as
`X-CSRF-Token`, URNs, URLs, and dotted schema identifiers. zxcvbn rates
such text as weak through its dictionaries, which Shannon entropy has
none of, so the rule now also requires no whitespace, a letter, and
digits making up at least a fifth of the value.

The second run reported one finding: the RabbitMQ default
`amqp://guest:guest@localhost:5672/` in a golib adapter's default options,
matched by the password-in-URL format. It is a well-known local default
rather than a secret; a suppression with that reason fits. The
application monorepo's existing `//nolint:gosec` G101 exclusions name
token endpoint URLs and other non-secrets, which the tightened rule no
longer reports.

## Presets

The ticket suggests the restriction preset, and the evidence agrees: a
random-looking literal under a credential-like name is often a test vector,
an example, or an identifier rather than a secret.

## Tier, Generated Files, Versions, And Suppressions

The rule visits assignments, value specifications, binary expressions, and
composite literals. It skips test files, generated files, and packages with
type errors, supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Moving a credential out of source needs a secret store and a
rotation.

## Compatibility

The rule is a new opt-in restriction rule. It changes no profile, so this
is a minor change.
