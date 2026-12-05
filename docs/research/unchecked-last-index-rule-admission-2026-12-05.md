# Unchecked Last Index Rule Admission, 2026-12-05

## Defect

`items[len(items)-1]` panics with index -1 when `items` is empty, as it is
when a query, a carrier response or a filter returns nothing. The candidate
came from a comment on DEVELOP-6616. `unchecked-split-index` already covers
split results.

## Sources

The Go specification on index expressions ("a constant index must be
non-negative ... otherwise, if x is out of range at run time, a run-time
panic occurs").

## Existing Coverage

No Glippy rule, `go vet` analyzer or Staticcheck check reports an end index
without a length check.

## Contract

Within one top-level function, the rule reports `x[len(x)-k]` with a
constant `k` of at least 1 on a plain local slice, string or array pointer
unless the function, before the index, compares `len(x)`, a conversion of it
such as `int64(len(x))`, or `x` with `""`; the index sits in a range loop over
`x`; or `x` was last set by an append of at least one value, a non-empty
literal, or `strings.Split` or `SplitAfter`, which never return an empty
slice.

## Near Misses

Each has a fixture: a length check, a range loop, an append, a split result,
a non-empty literal, a non-constant offset, a struct field, an empty-string
check and a converted-length check. A `strings.Fields` result is reported,
because it can be empty.

## Noise

A read-only run over the 12 application monorepo modules, the 139 golib
modules and Glippy reported 176 sites, 131 of them in tests. Most of the 45
production sites are correct code whose non-emptiness a function-local rule
cannot see: stacks and heaps popped only when non-empty by construction, such
as `go-clock/manual/events.go` and several Glippy AST walkers, HMAC digests in
`go-identity/mfa/totp.go`, and reference chains in `go-openapi`. Two depend on
validation elsewhere and could see an empty input if it changed: an AES-CBC
plaintext buffer sized from its ciphertext in
`mono/apps/track/internal/track/legacymigrate/laravel_encrypted_json.go`, and
a rows slice in `mono/apps/ship/.../matkahuolto/provider.go`. Neither is a
confirmed defect.

## Preset

The rule reports code that cannot fail as written as well as code that can,
so under the rule admission policy it joins the opt-in `restriction` preset
for code that wants every end index guarded where it is used. No narrower
form separates the defects: they look exactly like the invariant-protected
sites.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for builtin calls and variable identity. It reads whole
files, skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. What an empty input should do is a program decision.
