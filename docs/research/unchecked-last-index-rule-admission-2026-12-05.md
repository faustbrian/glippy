# Unchecked Last Index Rule Admission, 2026-12-05

## Decision

Rejected. The corpus shows a large number of reports and no clear defect;
emptiness is almost always ruled out by invariants a function-local rule
cannot see.

## Candidate

`items[len(items)-1]` panics with index -1 when `items` is empty. The
candidate from a comment on DEVELOP-6616 reports `x[len(x)-k]` with a
constant `k` of at least 1 when no length check dominates it.
`unchecked-split-index` already covers split results.

## Prototype

A types-tier prototype reported such an index on a plain local slice, string
or array pointer unless the function compared `len(x)` earlier, the index sat
in a range loop over `x`, or `x` was last set by an append of a value, a
non-empty literal or `strings.Split`.

## Evidence

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 183 sites, 132 of them in tests. Among the 51
production sites:

- stacks and heaps popped only when non-empty by construction, such as
  `go-clock/manual/events.go` and several Glippy AST walkers;
- strings checked with `value == ""` rather than `len`, as in
  `go-http-signature/message.go`;
- slices whose length a caller or a type guarantees, such as HMAC digests in
  `go-identity/mfa/totp.go` and reference chains in `go-openapi`;
- slices guarded by a comparison of a converted length, such as
  `int64(len(messages)) == scanLimit` in `go-queue`.

Two sites could plausibly see an empty input: an AES-CBC plaintext buffer
sized from its ciphertext in
`mono/apps/track/internal/track/legacymigrate/laravel_encrypted_json.go`, and
a rows slice in `mono/apps/ship/.../matkahuolto/provider.go`. Both depend on
validation elsewhere and neither is a confirmed defect.

Recognizing more guard shapes would still leave most reports depending on
invariants outside the function, so the precision cannot reach the level a
suspicious or even nursery rule needs.

## Recommendation

Revisit with SSA value-range or non-nil facts that carry lengths across
calls. Code that wants the guarantee can use `slices` helpers or check
`len` explicitly.
