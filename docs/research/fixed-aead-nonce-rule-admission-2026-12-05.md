# Fixed AEAD Nonce Rule Admission, 2026-12-05

## Defect

An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two
messages under one key with the same nonce. With GCM, two messages under one
nonce reveal the XOR of their plaintexts and let an attacker recover the
authentication key and forge messages (NIST SP 800-38D, section 8). A nonce
written as a literal, made with `make` and never filled from `crypto/rand`,
or kept in a package-level variable is the same for every message. This
candidate was added to DEVELOP-6618 in a ticket comment.

## Existing Coverage

No Glippy rule checks nonces.

## When A Fixed Nonce Is Safe

A fixed nonce is a defect only when one key seals more than one message with
it. Some designs use a key exactly once and a fixed nonce on purpose: age
derives a fresh key for every file and seals each chunk with a counter
nonce, and HPKE-style one-shot keys seal a single message. AES-GCM-SIV
tolerates a repeated nonce, leaking only whether two plaintexts are equal,
but it is not in the standard library. So this record admits two rules:

- `fixed-aead-nonce` (suspicious) reports a fixed nonce only when reuse is
  provable: the AEAD lives beyond the call, as a field, a package-level
  variable, or a parameter, so the same key seals other messages; or the
  same nonce reaches `Seal` inside a loop or in more than one `Seal` in the
  function. The message names which of these applies.
- `fixed-aead-nonce-local` (restriction) reports a fixed nonce with an AEAD
  built in the same function that seals once, the single-use-key shape, so
  a codebase can review each key's lifetime. Its message says the nonce is
  safe only if the key encrypts exactly one message.

## Contract

Both rules check the nonce argument of `Seal` on `crypto/cipher.AEAD`. A
nonce is fixed when it is:

- a composite literal whose every element is constant, or a conversion of a
  constant such as `[]byte("fixed")`;
- a package-level variable that no function in the package passes to a
  call, copies into, writes or increments an element of, or reassigns; or
- a local variable assigned only from `make` or such a literal, which its
  function treats the same way.

`Seal` and `Open` on an AEAD do not count as filling a nonce, so a nonce
passed to two `Seal` calls stays fixed. A nonce sliced into another
variable counts as filled, which is a known gap.

## Near Misses

Each has a fixture: nonces filled with `rand.Read` or `io.ReadFull`; a
counter nonce written with `binary.BigEndian.PutUint64`; a counter nonce
incremented with `nonce[i]++` in a loop; a package-level counter nonce
advanced under a mutex in another function; a nonce filled with `copy`; a
nonce parameter; a literal with a non-constant element; a nonce sliced from
another buffer; and test files. The single-use ChaCha20-Poly1305 key, an
AEAD built and used once with a zero nonce, is a near miss for
`fixed-aead-nonce` and a finding for `fixed-aead-nonce-local`. Positives
include an AEAD in a parameter or a field, a package-level nonce, a nonce
reused in a loop, and one nonce passed to two `Seal` calls.

## False-Positive Boundary

Passing the nonce to any call other than `Seal` or `Open` counts as filling
it, even a call that only reads it, so some fixed nonces are missed. A nonce that comes from a field
or a parameter is not followed. `Open` is not checked, because decryption
with a fixed nonce reveals nothing new.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing for either rule,
before and after the split. The AEAD users, Track's notification codec and
secret vault, Ship's evidence cipher, and `go-api-query`'s cursor, read a
fresh nonce for every message with `io.ReadFull` from a random source. The
rules are preventive.

Eight golib modules did not load because their local dependencies are out
of step and were not checked: `go-identity/apikey/postgres`,
`go-identity/http/scim`, `go-identity/http/session`, `go-identity/oauth`,
`go-identity/reference`, `go-identity/risk/postgres`,
`go-library-tools/release/compatibility-consumer`, and `go-passkey`.

## Presets

`fixed-aead-nonce` is `suspicious`; `fixed-aead-nonce-local` is
`restriction`, enabled only by exact ID. Both carry the safety and
suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the `cipher.AEAD` method and variables. It visits
calls, skips test files, generated files, and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. A random nonce and a counter nonce have different size and key
rotation limits.

## Compatibility

`fixed-aead-nonce` is new in the `suspicious` preset and
`fixed-aead-nonce-local` is a new opt-in rule. Neither changes the
`default` or `recommended` profiles, so this is a minor change; `strict`
and `pedantic` include `fixed-aead-nonce`.
