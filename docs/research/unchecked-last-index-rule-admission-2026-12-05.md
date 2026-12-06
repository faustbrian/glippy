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
constant `k` of at least 1 on a plain local slice or string unless:

- between the last assignment to `x` before the index and the index, the
  function compares `len(x)`, a conversion of it such as `int64(len(x))`,
  or `x` with `""` or `nil`;
- `x` came from splitting or matching a plain variable, and the function
  checks that input before the index, on the branch where the check holds,
  with no assignment to the input between the check and the split, in the
  producer-specific way the `short-result-last-index` record describes;
- the index sits in a range loop over `x`; or
- `x` was last set to a value with at least `k` elements, in a statement
  whose block encloses the index with no loop body, branch, case or
  function literal between them: an append of at least `k` values, a
  literal of at least `k` elements or bytes, or, for `k` of 1, a `strings`
  or `bytes` Split or SplitAfter result, which is never empty.

An index whose operand was last set from a result that ordinary input
leaves short is reported by `short-result-last-index` instead, so the two
rules never report the same index. Arrays and array pointers are not
checked, because their length is a constant and a bad end index fails to
compile. Slice bounds such as `s[:len(s)-1]` and `x[len(x)-1:]` panic on an
empty value too, but are not reported; most are trims whose input a caller
guarantees.

## Near Misses

Each has a fixture: a length check, a range loop, an append, a split result
indexed at 1, a non-empty literal, a non-constant offset, a struct field, an
empty-string check, a converted-length check, a nil check, a slice bound, an
array and an array pointer. An append of one value indexed at 2, a
one-element literal indexed at 2, a slice filled by a conditional append in
a loop, a literal assigned in one branch, and a length checked before a
later reassignment are positives.

## Noise

The latest read-only run, on 2026-12-06, covered every module in the
monorepo and golib at any depth, 268 modules including Glippy, and
reported 281 sites, 162 of them in tests. Counting checks on a split or
matched input as evidence, including a check in a tagless `switch` case,
removed none of them. Of the 119 production sites, 73 are in the modules
an earlier run covered (the 12 application monorepo modules, the 139
top-level golib modules and Glippy), which reported 80 then; the other 46
are in nested modules that run skipped, mostly `go-identity` storage
modules, and were not classified one by one. Most of the earlier
production sites are correct code whose non-emptiness a function-local rule
cannot see:

- stacks and heaps popped only when non-empty by construction, as in
  `go-clock/manual/events.go`, the `go-merkle-tree` builders and several
  Glippy AST walkers;
- slices filled in a loop and then read, such as merged ranges in `go-xsd`
  and `go-ecma-regexp`, which the enclosing-block contract no longer
  accepts as evidence;
- cursor pages read only when `hasMore` is set, as in
  `mono/apps/postal/.../reconciliation_facts.go`,
  `mono/apps/track/.../semantic_inventory_merger.go` and the
  `go-oauth-server` and `go-queue-control-plane` stores;
- HMAC digests in `go-identity/mfa/totp.go` and reference chains in
  `go-openapi`.

Two depend on validation elsewhere and could see an empty input if it
changed: an AES-CBC plaintext buffer sized from its ciphertext in
`mono/apps/track/internal/track/legacymigrate/laravel_encrypted_json.go`,
and a rows slice in `mono/apps/ship/.../matkahuolto/provider.go`. Neither
is a confirmed defect. The earlier contract reported 176 sites, 45 outside
tests; the 34 new production sites come from requiring the evidence to
enclose the index and the check to follow the last assignment.

## Preset

The rule reports code that cannot fail as written as well as code that can,
so under the rule admission policy it joins the opt-in `restriction` preset
for code that wants every end index guarded where it is used. Its narrow,
low-noise form is admitted to `suspicious` as `short-result-last-index`,
with its own record.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for builtin calls and variable identity. It reads whole
files, skips generated files and packages with type errors, supports Go 1.25
and later, and honors ordinary suppressions.

## Fix

None. What an empty input should do is a program decision.
