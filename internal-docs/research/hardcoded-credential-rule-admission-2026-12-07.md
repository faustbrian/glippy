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
bits per byte. Glippy has no zxcvbn dependency and adds none. zxcvbn's
dictionaries are what rate text as weak, so the rule rejects text shapes
directly instead, after trimming trailing control bytes such as the NUL
that ends a binary header constant:

- a value with a space or no-break space, as in SQL; other whitespace
  bytes such as `\n` or `\t` may belong to an escaped binary key, so they
  do not exclude a value;
- a value with `://`, as in URLs, whose passwords the format check still
  catches;
- two or more letter-only words separated by `-._:/` that, together with
  short version segments such as `v1` or `2`, make up at least three
  quarters of the value, as in header names, URNs, and versioned dotted
  identifiers; a vendor-prefixed key such as `sk-proj-...` has short
  prefix words and a long random part, so it stays a candidate;
- a letters-only CamelCase identifier, split before each capital that
  follows a lowercase letter and before the last capital of an acronym
  followed by a lowercase letter, whose two or more segments are all
  acronyms of 2 to 5 capitals or words of 2 or more letters with a
  lowercase letter and a vowel,
  such as `TokenURL` or `SCIMManagedUsersSearchBearer`. A random
  mixed-case string has segments without vowels. A passphrase of words,
  such as `CorrectHorseBattery`, is missed, as zxcvbn also rates it down.

A remaining value counts when it mixes at least two of lowercase,
uppercase, and digits and its first 16 bytes carry at least 3 bits of
Shannon entropy per byte. gosec's 40-bit total at 16 bytes is 2.5 bits per
byte, so the per-byte bar is the stricter one and also covers values from
8 to 15 bytes, which a fixed 40-bit total would exclude. Like gosec, names
match as substrings, so `pw` also matches names such as `upward`.

A known credential format is reported without the randomness check. gosec
applies the check to formats too, so the rule reports a superset there,
such as a well-known default password in a URL.

The rule reports the string literal rather than the whole statement, so a
suppression covers exactly the value.

Positives with fixtures include two letters-only random secrets, a base64
secret, a 10-byte strong password, two vendor-prefixed keys, a
test-mode payment key, a key written with an escaped NUL byte in the
middle, a key with escaped newline and tab bytes, and a capital-heavy
random value. Near misses with fixtures: a
low-entropy default such as `changeme`, a repeated character, a header
name, a dotted identifier, a versioned header, a URN, CamelCase
identifiers, a passphrase, a versioned header ending in a NUL byte, a SQL
statement, a digits-only value, a short
value, an environment lookup, a non-matching
name, a literal in a multi-value assignment under a non-matching name,
values from a map, an ordering comparison, a positional composite literal,
an unkeyed slice, a non-string value, and test files, which need fake
credentials. The AWS key, GitHub token, private key header, and URL
password formats have fixtures, built so the test source itself holds no
complete credential that a repository scanner would flag; the other
patterns are gosec's regular expressions unchanged.

## Frequency And Classification

A capped, read-only run over the 10 application modules in the external
application codebase and the 248 golib modules, nested modules included,
first used Shannon entropy alone and reported 237 findings. Almost all were
text under credential-like names: SQL statements, header names such as
`X-CSRF-Token`, URNs, URLs, and dotted schema identifiers. zxcvbn rates
such text as weak through its dictionaries, which Shannon entropy has
none of, so the rule now also requires no whitespace, a letter, and
digits making up at least a fifth of the value.

Later runs tuned the shape checks. Requiring digits to make up a fifth
of the value reported one finding but missed most generated secrets, about
16 percent of whose characters are digits, and every value under 12 bytes.
Excluding any value with two letter-only words missed vendor-prefixed
keys. With the checks above, CamelCase identifiers, versioned headers,
and trailing control bytes trimmed, the final run reports one
finding: the RabbitMQ default `amqp://guest:guest@localhost:5672/` in a
golib adapter, matched by the URL password format. It is a well-known
local default; a suppression with that reason fits. The application
codebase's existing gosec G101 exclusions name token endpoint URLs and
other non-secrets, which the rule does not report.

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
