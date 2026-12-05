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

## Contract

The rule reports the nonce argument of `Seal` on `crypto/cipher.AEAD` when
it is:

- a composite literal, or a conversion of a constant such as
  `[]byte("fixed")`;
- a package-level variable; or
- a local variable assigned only from `make` or a composite literal, which
  the function never passes to another call, copies into, writes an element
  of, or slices into another variable.

The last condition accepts `rand.Read(nonce)`, `io.ReadFull(rand.Reader,
nonce)`, and counter nonces written with `binary.BigEndian.PutUint64`.

## Near Misses

Each has a fixture: nonces filled with `rand.Read` or `io.ReadFull`, a
counter nonce, a nonce filled with `copy`, a nonce parameter, a nonce sliced
from another buffer, and test files.

## False-Positive Boundary

Passing the nonce to any call counts as filling it, even a call that only
reads it, so some fixed nonces are missed. A nonce that comes from a field
or a parameter is not followed. `Open` is not checked, because decryption
with a fixed nonce reveals nothing new.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing. The AEAD users,
Track's notification codec and secret vault, Ship's evidence cipher, and
`go-api-query`'s cursor, read a fresh nonce for every message with
`io.ReadFull` from a random source. The rule is preventive.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the `cipher.AEAD` method and variables. It visits
calls, skips test files, generated files, and packages with type errors,
supports Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. A random nonce and a counter nonce have different size and key
rotation limits.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
