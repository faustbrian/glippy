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
wraps each file key for each recipient with a zero nonce, because every
recipient's wrapping key is fresh and seals only that one file key, and
HPKE-style one-shot keys seal a single message. AES-GCM-SIV tolerates a
repeated nonce, leaking only whether two plaintexts are equal, but it is not
in the standard library. A first review cycle showed that reporting every
fixed nonce with an AEAD from a parameter or a helper reported these
designs, so this record admits two rules with a narrow split:

- `fixed-aead-nonce` (suspicious) reports a fixed nonce only when reuse is
  provable: (a) the `Seal` receiver is a field of a value that is not local
  to the enclosing function declaration, or a package-level variable; or
  (c) the `Seal` runs in a loop body, the receiver is declared outside that
  loop and the loop neither assigns it, takes its address, nor calls a
  pointer method on it, the plaintext or additional data can change between
  iterations, and no statement list from the `Seal` up to the loop body ends
  in a statement that leaves the loop: a `return`, a `goto`, a `panic`, or a
  `break` or labeled `continue` that targets the loop or a statement around
  it. A `Seal` of an unchanged message, such as one broadcast to several
  connections or retried, produces the same ciphertext each time and leaks
  nothing, so it is left to the restriction rule, and so is a `Seal` in a
  `for` statement's init or a range expression, which runs once. The
  message names which of these applies.
- `fixed-aead-nonce-local` (restriction) reports every other fixed nonce:
  an AEAD from a parameter, a call result, or a local value, which may hold
  a single-use key; a `Seal` in a loop that leaves the loop after it; and
  one AEAD that seals twice with fixed nonces in one function, so a
  codebase can review each key's lifetime. Its message says the nonce is
  safe only if the key encrypts exactly one message. A one-shot wrapper
  struct received as a parameter or method receiver is reported by the
  suspicious rule through its field and needs a suppression.

A third suspicious shape, (b), one receiver sealing twice with fixed
nonces in one statement list or nested blocks, was dropped after three
review rounds. Whether both `Seal` calls run depends on control flow the
rule cannot see: switch cases, early returns, and a receiver reassigned
between them each made it report a key that seals once. Those inputs are
now `fixed-aead-nonce-local` findings and suspicious near misses.

## Contract

Both rules check the nonce argument of `Seal` on `crypto/cipher.AEAD`. A
nonce is fixed when it is:

- a composite literal whose every element is constant, a conversion of a
  constant such as `[]byte("fixed")`, or `make`;
- a package-level variable that no function in the package passes to a
  call, calls a method on, copies into, writes or increments an element of,
  reassigns, or reads in another assignment or `var` declaration; or
- a local variable assigned only from `make` or such a literal, which its
  function treats the same way.

`Seal` and `Open` on an AEAD do not count as filling a nonce. Any other
assignment or `var` declaration that reads the nonce, and any method called
on it, counts as filling it, so a fixed nonce copied or sliced into another
variable is missed.

Locality for (a) is decided against the outermost function declaration, so
a struct built in a function and used inside a closure there stays local;
in a function literal assigned to a package-level variable, against the
outermost literal. A nonce passed to `Seal` inside another call, as in
`conn.Write(aead.Seal(nil, nonce, m, nil))`, is not counted as filled; the
first version counted it, which hid such loops.

## Near Misses

Each has a fixture. Filled nonces, for both rules: `rand.Read` and
`io.ReadFull`; a counter written with `binary.BigEndian.PutUint64`; a
counter incremented with `nonce[i]++` in a loop; a package-level counter
advanced under a mutex in another function; a package-level nonce filled in
`init` in a second file; `copy`; a method call that receives the nonce; a
method called on the nonce; a nonce read into another variable, by
assignment or `var` declaration, that is then filled; a nonce parameter;
and a literal with a non-constant element. Single-use shapes, which the
suspicious rule leaves alone and `fixed-aead-nonce-local` reports: an AEAD
parameter; a `wrap(aead, fileKey)` helper; age's multi-recipient loop, which
builds a fresh AEAD inside the loop for each recipient; two keys sharing one
zero nonce; exclusive `if`/`else` branches that each seal once;
`mustGCM(key).Seal`; a local struct that holds the AEAD, also when a
closure in the function seals with it; a single-use ChaCha20-Poly1305 key;
one AEAD sealing with two different zero nonces; one AEAD sealing in two
switch cases; and a `Seal` in a loop over an outer AEAD that is followed by
a `return`, inside an `if` or a `select` case, a `break`, a `panic`, a
`goto`, a labeled `break` of an outer loop, or a labeled `continue` of an
outer loop. Positives for the suspicious rule: a field of a parameter
struct, by value and by pointer; a field of a method receiver; a
package-level AEAD; a package-level nonce; a nonce passed to `Open` and then
`Seal`; and a `Seal` in a loop over an AEAD built before it, including one
whose statement list ends in a `continue`, a channel receive, a plain call,
a `fallthrough`, or a `break` of a switch inside the loop, and one passed
to a writer inside the loop. The third review added restriction-only
fixtures for a message broadcast to several connections, a local struct in
a package-level function literal, `Seal` in a `for` init and a range
expression, a receiver changed by a pointer method or by taking its
address, an early `return` before a second `Seal`, and a receiver
reassigned between two `Seal` calls.

## False-Positive Boundary

Passing the nonce to any call other than `Seal` or `Open` counts as filling
it, even a call that only reads it, so some fixed nonces are missed. A nonce that comes from a field
or a parameter is not followed. `Open` is not checked, because decryption
with a fixed nonce reveals nothing new.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported nothing for either rule, before
and after the split. The AEAD users, application A's notification codec and
secret vault, application B's evidence cipher, and `go-api-query`'s cursor, read
a fresh nonce for every message with `io.ReadFull` from a random source. The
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
